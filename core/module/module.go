// Package module 是「選用模組」的最小註冊機制(做法一:編譯時決定)。
//
// 模組是獨立的 Go 套件(例如 core/modules/integrations),在自己的 init() 呼叫 Register;
// 要不要編進去由各入口程式(main)決定:用 `import _ "omixor-core/modules/…"` 才會編進去,沒 import 就完全不在執行檔裡
// (同 Caddy 的 xcaddy、CoreDNS 的 plugin.cfg)。各入口程式把要 import 的模組列在同目錄的 modules.go 一個檔(發行組合)。
//
// 核心本身不 import 任何模組;核心在這些地方把「已註冊的模組」接進去:
//
//	功能清單:Register 時把模組擁有的功能登記到 model.Features(見 model.RegisterFeature);
//	          沒註冊的模組,它的功能不出現在 /api/system/features 與 /api/orgs/{org}/system(就像那功能不存在)
//	API 路由:core/api 組路由時呼叫每個模組的 Routes;沒註冊的模組,路由不存在(404)
//	資料:模組透過 store 的通用「組織設定文件」(store.OrgDoc,GetOrgDoc/SaveOrgDoc)存自己的設定,不需要在 store 加專屬方法
//
//	MCP 工具:core/mcp 的管理端點(/mcp/org/{org})與統一入口(/mcp)列出並執行每個模組的 Tools(見 ModuleTool、mcp.ModuleTools);
//	          沒註冊的模組,它的工具不在 tools/list(就像工具不存在);工具預設不是唯讀,OAuth 唯讀授權只開放明確標 ReadOnly 的
//
// 這是第一個試點,只做最小可行:之後要的話再加背景工作等欄位。
// Register 只能在 init() 呼叫(不上鎖;程式開始跑之後清單不再變)。
package module

import (
	"context"
	"fmt"
	"net/http"
	"sort"

	"omixor-core/backend"
	"omixor-core/config"
	"omixor-core/consoleimport"
	"omixor-core/model"
	"omixor-core/moduledb"
	"omixor-core/service"
)

// Handler 已驗證身分的 API 處理函式(同 core/api 內部用的形式)
type Handler func(w http.ResponseWriter, r *http.Request, p *model.Principal)

// API 核心 api 交給模組註冊路由用的工具(驗證、讀寫 JSON 的方式和核心的路由一致)
type API struct {
	Svc *service.Service
	// DB 模組存取資料庫的介面;伺服器接好之前是 nil(模組要自行處理 nil)
	DB moduledb.DB
	// Authed 要 omixor token
	Authed func(Handler) http.HandlerFunc
	// AuthedOrAgent omixor token 或角色憑證(Bearer <agentId>:<secret>)
	AuthedOrAgent func(Handler) http.HandlerFunc
	// Reply 成功回 {"result": v};錯誤依 service.Code 回狀態碼與 {"error"}
	Reply func(w http.ResponseWriter, v any, err error)
	// Read 讀 JSON body(空的 body 不算錯)
	Read func(r *http.Request, v any) error
	// Bad 400 格式錯誤
	Bad func(w http.ResponseWriter, err error)
}

// ToolCall 一次模組工具呼叫的執行環境(core/mcp 從連線組出來;模組不必 import mcp)
type ToolCall struct {
	// Org 這次呼叫的組織 id(管理端點取自路徑,統一入口取自 org 參數;已驗證是成員)
	Org string
	// Backend 呼叫者身分的 backend(本機核心是 *backend.Local,權限由 service 強制)
	Backend backend.Backend
	// Args 工具參數(JSON 解出來的原樣;org 已拿掉)。要型別轉換的輔助函式用 mcp.Args{Raw: Args}
	Args map[string]any
}

// ModuleTool 模組提供的一個 MCP 工具。規格(標題、說明、參數)給 LLM 看,一律英文;
// 工具名稱不能和核心工具(model.CoreTools)或其他模組重複(Register 會 panic)
type ModuleTool struct {
	// Name 工具名稱(snake_case)
	Name string
	// Title、Description 英文標題與說明(tools/list 的 title 與 description)
	Title, Description string
	// Schema 參數的 JSON Schema(type object)
	Schema map[string]any
	// ReadOnly 純讀取、沒有任何寫入副作用:OAuth 唯讀授權(mcp:read)才開放;預設 false = 唯讀授權看不到也呼叫不到。
	// OAuth 寫入 / 管理員授權另有明確白名單(model.OAuthWriteTools),模組工具不在裡面,所以只有 omx_ 使用者 token 能呼叫寫入型的模組工具
	ReadOnly bool
	// Feature 這個工具屬於哪個功能(model.Feature 的 key,例如 development.repos);非空時,組織把該功能關掉就拒絕呼叫。空字串 = 不看功能開關
	Feature string
	// Fn 工具的實作。錯誤用 service 的錯誤(帶狀態碼)或一般 error,mcp 會轉成給 LLM 看的結果
	Fn func(c ToolCall) (any, error)
}

// Module 一個選用模組
type Module struct {
	// ID 模組代號(英數,例如 integrations)
	ID string `json:"id"`
	// Name 顯示名稱
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Features 模組擁有的功能(登記到 model.Features;Parent 是既有頁面時排在該頁面的分頁最後)
	Features []model.Feature `json:"-"`
	// Configure 啟動時讀維運者的設定(環境變數)並檢查;回錯誤就讓伺服器拒絕啟動(訊息要能直接給維運者看,不含機密)。可以是 nil。
	// 要在建立路由(Routes)之前呼叫(見 ConfigureAll);沒呼叫(測試、console)時模組用預設值
	Configure func(cfg *config.Config) error `json:"-"`
	// Routes 註冊模組的 API 路由(可以是 nil)
	Routes func(mux *http.ServeMux, api API) `json:"-"`
	// Tools 模組提供的 MCP 工具(可以是 nil;順序就是 tools/list 的順序)
	Tools []ModuleTool `json:"-"`
	// Migrations 模組的資料庫遷移宣告(版本從 1 嚴格遞增;表名要是 omixor_<代號>_*);執行見 Migrations()
	Migrations []Migration `json:"-"`
	// Web 開放給網頁登入的路由與網頁能力(nil = 不開放);見 WebRoutes、WebCaps
	Web *WebSurface `json:"-"`
	// Start 背景工作:ConfigureAll 之後由 StartAll 呼叫,回傳的 stop 在關閉時呼叫。可以是 nil
	Start func(ctx context.Context, rt Runtime) (stop func()) `json:"-"`
	// ImportConsole 匯入舊 console 裡屬於這個模組的資料(omixor-server import-console,見 core/consoleimport);可以是 nil
	ImportConsole func(r *consoleimport.Run) error `json:"-"`
	// SingleProcess 只能在單一行程運作,不可掛在雲端伺服器(見 RejectSingleProcess)
	SingleProcess bool `json:"-"`
}

// Info 給用戶端看的模組資訊(GET /api/modules)
type Info struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Features    []string `json:"features"`
}

var modules []Module

// Register 註冊模組(在模組套件的 init() 呼叫)。id 空白或重複會 panic;功能 key 重複也會 panic(見 model.RegisterFeature)
func Register(m Module) {
	if m.ID == "" {
		panic("模組 id 空白")
	}
	if Has(m.ID) {
		panic("模組重複註冊:" + m.ID)
	}
	checkTools(m)
	checkMigrations(m)
	checkWeb(m)
	for _, f := range m.Features {
		model.RegisterFeature(f)
	}
	modules = append(modules, m)
}

// checkTools 工具的登記錯誤在啟動時就 panic:名稱空白、沒有實作、和核心工具或其他模組的工具重複
func checkTools(m Module) {
	seen := map[string]bool{}
	for _, t := range All() {
		for _, x := range t.Tools {
			seen[x.Name] = true
		}
	}
	for _, t := range m.Tools {
		switch {
		case t.Name == "" || t.Fn == nil:
			panic("模組 " + m.ID + " 的工具名稱空白或沒有實作:" + t.Name)
		case seen[t.Name]:
			panic("模組工具名稱重複:" + t.Name)
		}
		if _, core := model.CoreToolByName(t.Name); core {
			panic("模組工具不能和核心工具同名:" + t.Name)
		}
		seen[t.Name] = true
	}
}

// Tools 已註冊模組提供的全部工具(依模組 id、各模組宣告的順序)
func Tools() []ModuleTool {
	var out []ModuleTool
	for _, m := range All() {
		out = append(out, m.Tools...)
	}
	return out
}

// ToolByName 找模組工具(沒有或模組沒編進來回 false)
func ToolByName(name string) (ModuleTool, bool) {
	for _, t := range Tools() {
		if t.Name == name {
			return t, true
		}
	}
	return ModuleTool{}, false
}

// RegisterForTest 測試用:註冊一個假模組,測試結束(Cleanup)自動拿掉,不影響其他測試。
// 只能在測試開頭、建立端點之前呼叫;不能同時有平行測試依賴模組清單
func RegisterForTest(t interface{ Cleanup(func()) }, m Module) {
	Register(m)
	t.Cleanup(func() {
		for i := range modules {
			if modules[i].ID == m.ID {
				modules = append(modules[:i], modules[i+1:]...)
				return
			}
		}
	})
}

// ConfigureAll 讓每個已註冊的模組讀設定(啟動時、建立 API 路由之前呼叫一次);第一個失敗就回錯誤,訊息註明是哪個模組
func ConfigureAll(cfg *config.Config) error {
	for _, m := range All() {
		if m.Configure == nil {
			continue
		}
		if err := m.Configure(cfg); err != nil {
			return fmt.Errorf("模組 %s 的設定不對:%w", m.ID, err)
		}
	}
	return nil
}

// All 已註冊的模組(依 id 排序)
func All() []Module {
	out := append([]Module{}, modules...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Has 這次編譯有沒有這個模組
func Has(id string) bool {
	for _, m := range modules {
		if m.ID == id {
			return true
		}
	}
	return false
}

// Infos 已註冊模組的資訊(依 id 排序)
func Infos() []Info {
	out := []Info{}
	for _, m := range All() {
		keys := []string{}
		for _, f := range m.Features {
			keys = append(keys, f.Key)
		}
		out = append(out, Info{ID: m.ID, Name: m.Name, Description: m.Description, Features: keys})
	}
	return out
}
