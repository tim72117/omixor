package voice

import (
	"context"
	"errors"
	"fmt"
	"time"

	"omixor-core/model"
	"omixor-core/orgcreds"
	"omixor-core/service"
)

// 發佈:把審核過的 .voice.json 寫到網站(PUT /api/admin/scripts/<路徑>),再讀回比對(GET /api/scripts/<路徑>),同舊 console。
//
// 只有瀏覽器的人能發佈(service.RequireWebPublisher;server 的網頁登入層放行並已檢查 confirm:true、限頻、稽核 web.publish);
// omx_ token(代理、CLI)、OAuth、角色憑證都不行 —— 代理用的就是使用者的 omx_ token,所以不能讓 token 發佈。MCP 沒有發佈工具。
// 網站管理員 token 只在這裡取出、只送到組織設定的那台網站;不進回應、錯誤與紀錄。

// publishTimeout 一次發佈全部檔案的總時限(每個檔案各有 egress 自己的 30 秒時限)
const publishTimeout = 5 * time.Minute

// PublishInput 發佈的 body:confirm 一定要是 true(server 的網頁層先擋一次,這裡再擋,直接呼叫 REST 也不能略過)
type PublishInput struct {
	Confirm bool `json:"confirm"`
}

// Publish 發佈一個待審核的工作。全部檔案寫入並讀回一致才變成 published;有檔案失敗就維持 review,已成功的檔案記下來(再按一次不會重送)
func (v *svc) Publish(ctx context.Context, p *model.Principal, org, id string, in PublishInput) (*JobView, error) {
	if err := v.s.RequireWebPublisher(p, org); err != nil {
		return nil, err
	}
	if err := v.s.RequireFeature(org, featureVoice); err != nil { // 關掉功能後,待審核的工作也不能發佈
		return nil, err
	}
	if !in.Confirm {
		return nil, service.Fail(400, "confirm must be true to publish")
	}
	if err := v.need(); err != nil {
		return nil, err
	}
	if _, busy := v.publishing.LoadOrStore(id, struct{}{}); busy {
		return nil, service.Fail(409, "this job is already being published")
	}
	defer v.publishing.Delete(id)
	ctx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()

	j, err := v.jobs.get(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if j.State != stateReview {
		return nil, service.Fail(409, "only a job in review can be published (this one is %s)", j.State)
	}
	if j.Result == nil || len(j.Result.Files) == 0 {
		return nil, service.Fail(409, "this job has no changed files to publish")
	}
	target, err := v.target(ctx, org)
	if err != nil {
		return nil, err
	}

	marks := make([]string, len(j.Result.Files)) // 這次每個檔案的結果:"ok" 或失敗的句子;空 = 之前已經成功,略過
	var firstErr string
	failed := 0
	for i, f := range j.Result.Files {
		if f.Publish == "ok" {
			continue
		}
		if err := target.publishFile(ctx, f); err != nil {
			marks[i] = err.Error()
			failed++
			if firstErr == "" {
				firstErr = f.Path + ": " + marks[i]
			}
			continue
		}
		marks[i] = "ok"
	}

	now := v.s.NowTime()
	done, err := v.jobs.mutate(ctx, org, id, now.Time, func(j *Job) error {
		if j.State != stateReview || j.Result == nil || len(j.Result.Files) != len(marks) {
			return service.Fail(409, "the job changed while publishing (it may have been cancelled); check the website's scripts before retrying")
		}
		for i, m := range marks {
			if m != "" {
				j.Result.Files[i].Publish = m
			}
		}
		if failed > 0 {
			j.Message = fmt.Sprintf("publishing failed for %d of %d files; fix the cause and publish again (files already published are not sent again)", failed, len(marks))
			return nil
		}
		by := v.s.WhoActor(p)
		j.State, j.PublishedAt, j.PublishedBy = statePublished, &now, by
		j.Message = fmt.Sprintf("published %d file(s) and verified them by reading them back", len(marks))
		return nil
	})
	v.s.Audit(p, "voice.publish", org, map[string]any{"job": id, "files": len(marks), "failed": failed, "baseUrl": target.base})
	if err != nil {
		return nil, err
	}
	if failed > 0 {
		return nil, service.Fail(502, "publishing failed for %d of %d files (the job stays in review): %s", failed, len(marks), cut(firstErr, 300))
	}
	return &JobView{JobInfo: v.info(done, audioCount(done.Result)), Files: summaries(done.Result)}, nil
}

// target 發佈用的網站:組織設定的網址與已存的管理員 token
func (v *svc) target(ctx context.Context, org string) (siteTarget, error) {
	s, err := v.docs.load(org)
	if err != nil {
		return siteTarget{}, err
	}
	if !s.Configured() {
		return siteTarget{}, service.Fail(409, "the website URL is not configured: an organization admin must set it in the narration settings first")
	}
	c, err := v.creds.Token(ctx, org, CredKind)
	if errors.Is(err, orgcreds.ErrNoCredential) {
		return siteTarget{}, service.Fail(409, "no website admin token is saved for narration publishing: an organization admin must save the credential first")
	}
	if err != nil {
		return siteTarget{}, err
	}
	return siteTarget{base: s.BaseURL, token: c.Secret, d: sharedDoer()}, nil
}

// summaries 結果的檔案摘要(沒有內容)
func summaries(r *Result) []FileSummary {
	out := []FileSummary{}
	if r != nil {
		for _, f := range r.Files {
			out = append(out, FileSummary{Path: f.Path, SHA256: f.SHA256, Size: len(f.After), Publish: f.Publish})
		}
	}
	return out
}
