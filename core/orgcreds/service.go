package orgcreds

import (
	"context"
	"errors"
	"strings"

	"omixor-core/egress"
	"omixor-core/model"
	"omixor-core/secretbox"
	"omixor-core/service"
	"omixor-core/store"
)

// 組織憑證的規則。
//
//	讀狀態:組織成員(只有 kind、method、configured、account、hint、checkedAt、checkError;絕不回 token)
//	設定、刪除、重新驗證:組織管理員(伺服器管理員視同管理員);角色憑證、OAuth 連線不行
//
// 寫入是 write-only:沒有任何路徑能把存進去的 token 讀回來(只有 StoreSource 給後端的取用程式碼解密)。
// 設定前先驗證(Kind.Verify),驗證不過不存;沒設 OMIXOR_SECRET_KEY 不存(503),不退回明文。
// 稽核(integration.credential.set / .delete / .test)只記 kind、method、帳號,不記憑證。
// 沒登記的種類:設定、刪除、測試回 400,列表不列;表裡既有的列不動。

// lockID 讀了再改的鎖(service.ModuleLock)
const lockID = "orgcreds"

// Service 憑證的服務層:包核心的 service.Service(權限、稽核、時鐘、store、金鑰箱都用核心的)
type Service struct {
	Svc *service.Service
	// Source 取憑證的來源;nil = StoreSource(解密存在 store 的密文)
	Source TokenSource
	// Doer 驗證時對外連線的 client(交給 Kind.Verify 的 VerifyEnv);nil = 各種類自己建
	Doer egress.Doer
	// Verifiers 覆蓋某個 kind 的驗證(測試與宿主用);沒有的 kind 用登記的 Kind.Verify
	Verifiers map[string]VerifyFunc
}

// New 用核心的 service 建立
func New(svc *service.Service) *Service { return &Service{Svc: svc} }

// CredentialView 一種平台的憑證狀態(不含機密)
type CredentialView struct {
	Kind       string      `json:"kind"`
	Method     string      `json:"method,omitempty"`
	Configured bool        `json:"configured"`
	Account    string      `json:"account,omitempty"`
	Hint       string      `json:"hint,omitempty"`
	Scopes     []string    `json:"scopes,omitempty"`
	CheckedAt  *model.Time `json:"checkedAt,omitempty"`
	CheckError string      `json:"checkError,omitempty"`
	UpdatedAt  *model.Time `json:"updatedAt,omitempty"`
	// NeedsReauth 瀏覽器授權失效,要重新授權
	NeedsReauth bool `json:"needsReauth,omitempty"`
}

func viewOf(m store.OrgSecretMeta) CredentialView {
	return CredentialView{Kind: m.Kind, Method: m.Method, Configured: true, Account: m.Account, Hint: m.Hint, Scopes: m.Scopes,
		CheckedAt: m.CheckedAt, CheckError: m.CheckError, UpdatedAt: &m.UpdatedAt,
		NeedsReauth: m.Method == MethodOAuth && m.CheckError == ReauthRequired}
}

func (s *Service) source() TokenSource {
	if s.Source != nil {
		return s.Source
	}
	return StoreSource{Store: s.Svc.Store, Box: s.Svc.Secrets}
}

func (s *Service) lock() func() {
	m := s.Svc.ModuleLock(lockID)
	m.Lock()
	return m.Unlock
}

// ---- 讀 ----

// ListCredentials 已登記種類的憑證狀態(成員):沒設定的 configured = false;沒登記種類的列不列出
func (s *Service) ListCredentials(p *model.Principal, org string) ([]CredentialView, error) {
	if err := s.Svc.RequireViewer(p, org); err != nil {
		return nil, err
	}
	metas, err := s.Svc.Store.ListOrgSecretMeta(org)
	if err != nil {
		return nil, err
	}
	byKind := map[string]store.OrgSecretMeta{}
	for _, m := range metas {
		byKind[m.Kind] = m
	}
	kinds := Kinds()
	out := make([]CredentialView, 0, len(kinds))
	for _, k := range kinds {
		if m, ok := byKind[k.ID]; ok {
			out = append(out, viewOf(m))
		} else {
			out = append(out, CredentialView{Kind: k.ID})
		}
	}
	return out, nil
}

// requireCredAdmin 組織管理員,而且不是 OAuth 連線(Claude 的自訂 connector 就算帶了寫入授權也不能動憑證)
func (s *Service) requireCredAdmin(p *model.Principal, org string) error {
	if err := s.Svc.RequireOrgAdmin(p, org); err != nil {
		return err
	}
	if p.Via == model.ViaOAuth {
		return service.Fail(403, "credentials cannot be managed through an OAuth connection")
	}
	return nil
}

// requireWrite 能不能寫這種憑證:組織管理員(見 requireCredAdmin);WebOnly 的種類另外要求網頁登入
func (s *Service) requireWrite(p *model.Principal, org, kind string) (Kind, error) {
	if err := s.requireCredAdmin(p, org); err != nil {
		return Kind{}, err
	}
	k, err := kindFor(kind)
	if err != nil {
		return Kind{}, err
	}
	if k.WebOnly && (!p.Browser || p.Agent != nil || p.ReadOnly) {
		return Kind{}, service.Fail(403, "this credential can only be managed by an organization admin in the signed-in web UI")
	}
	return k, nil
}

// ---- 輸入檢查 ----

func kindFor(kind string) (Kind, error) {
	if k, ok := KindByID(kind); ok {
		return k, nil
	}
	ids := make([]string, 0, 4)
	for _, k := range Kinds() {
		ids = append(ids, k.ID)
	}
	return Kind{}, service.Fail(400, "unknown credential kind %q (use one of: %s)", trunc(kind, 32), strings.Join(ids, ", "))
}

func trunc(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// parsedCred 驗證過格式的輸入:要驗證與存的明文與提示
type parsedCred struct {
	method, secret, hint string
}

func parseInput(k Kind, in CredentialInput) (parsedCred, error) {
	method := strings.TrimSpace(in.Method)
	if method == "" {
		method = k.Methods[0]
	}
	if !containsFold(k.Methods, method) {
		return parsedCred{}, service.Fail(400, "method for %s must be one of %v", k.ID, k.Methods)
	}
	secret, hint, err := k.Parse(method, in)
	if err != nil {
		var se *service.Error
		if errors.As(err, &se) {
			return parsedCred{}, se
		}
		return parsedCred{}, service.Fail(400, "the credential input is invalid") // Parse 不照規矩回 service 錯誤時,不回顯原因
	}
	return parsedCred{method: method, secret: secret, hint: hint}, nil
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// ---- 驗證 ----

// verify 用憑證打一次平台;錯誤整理成可對外的(*service.Error,不含憑證)
func (s *Service) verify(ctx context.Context, k Kind, org string, c Cred) (Identity, error) {
	fn := k.Verify
	if o, ok := s.Verifiers[k.ID]; ok {
		fn = o
	}
	id, err := fn(ctx, VerifyEnv{Org: org, Svc: s.Svc, Doer: s.Doer}, c)
	if err == nil {
		return id, nil
	}
	var se *service.Error
	if errors.As(err, &se) {
		return Identity{}, se
	}
	return Identity{}, service.Fail(502, "credential verification failed: %s", PublicMessage(err))
}

// ---- 寫 ----

// SetCredential 設定(或換掉)一種平台的憑證(組織管理員):先驗證,通過才加密存起來。回傳狀態(不含 token)
func (s *Service) SetCredential(ctx context.Context, p *model.Principal, org, kind string, in CredentialInput) (*CredentialView, error) {
	k, err := s.requireWrite(p, org, kind)
	if err != nil {
		return nil, err
	}
	if s.Svc.Secrets == nil {
		return nil, ErrNoKey
	}
	c, err := parseInput(k, in)
	if err != nil {
		return nil, err
	}
	id, err := s.verify(ctx, k, org, Cred{Kind: kind, Method: c.method, Secret: c.secret})
	if err != nil {
		return nil, err
	}
	return s.put(ctx, p, org, k, c, id)
}

// put 加密、整列取代、撤銷舊的、稽核
func (s *Service) put(ctx context.Context, p *model.Principal, org string, k Kind, c parsedCred, id Identity) (*CredentialView, error) {
	box := s.Svc.Secrets
	if box == nil {
		return nil, ErrNoKey
	}
	sealed, err := box.SealWith([]byte(c.secret), secretContext(org, k.ID))
	if err != nil {
		return nil, service.Fail(500, "cannot encrypt the credential")
	}
	now := s.Svc.NowTime()
	row := store.OrgSecret{Sealed: sealed, OrgSecretMeta: store.OrgSecretMeta{Org: org, Kind: k.ID, Method: c.method,
		KeyID: secretbox.SealedKeyID(sealed), Hint: c.hint, Account: id.Account, Scopes: id.Scopes,
		CheckedAt: &now, UpdatedAt: now, SetBy: s.Svc.WhoActor(p)}}
	unlock := LockToken(org, k.ID)
	old, had := s.previous(ctx, org, k)
	err = s.save(row)
	unlock()
	if err != nil {
		return nil, err
	}
	detail := map[string]any{"kind": k.ID, "method": c.method, "account": row.Account}
	if had {
		s.revoke(ctx, org, k, old, &Cred{Kind: k.ID, Method: c.method, Secret: c.secret}, detail)
	}
	s.Svc.Audit(p, "integration.credential.set", org, detail)
	v := viewOf(row.OrgSecretMeta)
	return &v, nil
}

func (s *Service) save(row store.OrgSecret) error {
	defer s.lock()()
	return s.Svc.Store.SaveOrgSecret(row)
}

// DeleteCredential 刪掉一種平台的憑證(組織管理員);沒設定過 404
func (s *Service) DeleteCredential(p *model.Principal, org, kind string) (*CredentialView, error) {
	k, err := s.requireWrite(p, org, kind)
	if err != nil {
		return nil, err
	}
	ctx := context.Background() // 刪除與撤銷不跟著請求取消
	unlockToken := LockToken(org, kind)
	old, had := s.previous(ctx, org, k)
	unlock := s.lock()
	err = s.Svc.Store.DeleteOrgSecret(org, kind)
	unlock()
	unlockToken()
	if err != nil {
		return nil, err
	}
	detail := map[string]any{"kind": kind}
	if had {
		s.revoke(ctx, org, k, old, nil, detail)
	}
	s.Svc.Audit(p, "integration.credential.delete", org, detail)
	return &CredentialView{Kind: kind}, nil
}

// TestCredential 重新驗證已存的憑證(組織管理員),把結果(帳號、權限範圍、時間、失敗原因)寫回狀態。
// 驗證不過不算請求失敗:回 200,狀態的 checkError 是原因;憑證本身不動。沒設定過 404
func (s *Service) TestCredential(ctx context.Context, p *model.Principal, org, kind string) (*CredentialView, error) {
	k, err := s.requireWrite(p, org, kind)
	if err != nil {
		return nil, err
	}
	if _, err := s.Svc.Store.GetOrgSecret(org, kind); err != nil {
		return nil, err
	}
	var prepared error
	if k.Prepare != nil { // 可能換掉密文(更新權杖),所以在讀要寫回的那一列之前
		if err := k.Prepare(ctx, VerifyEnv{Org: org, Svc: s.Svc, Doer: s.Doer}); err != nil {
			var se *service.Error
			if prepared = error(service.Fail(502, "credential verification failed: %s", PublicMessage(err))); errors.As(err, &se) {
				prepared = se
			}
		}
	}
	row, err := s.Svc.Store.GetOrgSecret(org, kind)
	if err != nil {
		return nil, err
	}
	cred, err := s.source().Token(ctx, org, kind)
	if err != nil {
		return nil, err
	}
	var id Identity
	verr := prepared
	if verr == nil {
		id, verr = s.verify(ctx, k, org, cred)
	}
	now := s.Svc.NowTime()
	row.CheckedAt, row.CheckError = &now, ""
	if verr != nil {
		row.CheckError = verr.Error()
	} else {
		row.Account, row.Scopes = firstNonEmpty(id.Account, row.Account), id.Scopes
	}
	cur, err := s.updateCheck(row)
	if err != nil {
		return nil, err
	}
	s.Svc.Audit(p, "integration.credential.test", org, map[string]any{"kind": kind, "ok": verr == nil})
	v := viewOf(cur.OrgSecretMeta)
	return &v, nil
}

func firstNonEmpty(a ...string) string {
	for _, x := range a {
		if x != "" {
			return x
		}
	}
	return ""
}

// updateCheck 把驗證結果寫回;期間憑證被換掉(密文變了)就不覆蓋,回傳目前的那筆
func (s *Service) updateCheck(row *store.OrgSecret) (*store.OrgSecret, error) {
	defer s.lock()()
	cur, err := s.Svc.Store.GetOrgSecret(row.Org, row.Kind)
	if err != nil {
		return nil, err
	}
	if cur.Sealed != row.Sealed {
		return cur, nil
	}
	if err := s.Svc.Store.SaveOrgSecret(*row); err != nil {
		return nil, err
	}
	return row, nil
}
