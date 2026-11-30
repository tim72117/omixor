package voice

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"omixor-core/consoleimport"
	"omixor-core/model"
)

// 匯入舊 console 的旁白資料(整台一份,不分組織,所以要指定匯入到哪個組織):
//
//	voice-jobs.json      只匯入已結束的工作當歷史(published、failed;canceled、nothingToDo → cancelled);
//	                     沒做完的不匯入(排隊的會被代理真的執行;待發佈的缺檔案內容,不能審核)
//	voice-settings.json  bucket 與發佈網址(舊的連線);旁白專案路徑與查詢間隔屬於本機代理,不在 server
//
// 舊工作沒有存檔案內容,匯入的歷史沒有 diff:變動的檔案寫在紀錄裡,新音檔(知道 bucket 時)可以試聽。

const (
	consoleJobsFile     = "voice-jobs.json"
	consoleSettingsFile = "voice-settings.json"
)

type consoleVoiceSettings struct {
	Connection  string `json:"connection"`
	PollMinutes int    `json:"pollMinutes"`
	ShuttlePath string `json:"shuttlePath"`
	Bucket      string `json:"bucket"`
}

type consoleVoiceJob struct {
	ID          string      `json:"id"` // VJ-<n>
	State       string      `json:"state"`
	By          string      `json:"by"`
	All         bool        `json:"all"`
	Limit       *int        `json:"limit"`
	Scripts     []string    `json:"scripts"`
	Error       string      `json:"error"`
	PublishedAt *model.Time `json:"publishedAt"`
	PublishedTo string      `json:"publishedTo"`
	CreatedAt   model.Time  `json:"createdAt"`
	UpdatedAt   model.Time  `json:"updatedAt"`
	Changes     []struct {
		Path    string `json:"path"`
		Publish string `json:"publish"`
		Added   []struct {
			File string `json:"file"`
			Ms   int    `json:"ms"`
			Text string `json:"text"`
		} `json:"added"`
	} `json:"changes"`
	Log []struct {
		Date model.Time `json:"date"`
		Text string     `json:"text"`
	} `json:"log"`
}

// consoleState 舊狀態 → 現在的狀態;沒做完的回 false
func consoleState(s string) (state, note string, ok bool) {
	switch s {
	case "published":
		return statePublished, "", true
	case "failed":
		return stateFailed, "", true
	case "canceled":
		return stateCancelled, "", true
	case "nothingToDo":
		return stateCancelled, "there was no missing narration", true
	}
	return "", "", false
}

func importConsole(r *consoleimport.Run) error {
	_, hasJobs := r.Data.Docs[consoleJobsFile]
	_, hasSettings := r.Data.Docs[consoleSettingsFile]
	if r.VoiceOrg == "" {
		for _, f := range []string{consoleJobsFile, consoleSettingsFile} {
			if _, ok := r.Data.Docs[f]; ok {
				r.Claim(f)
				r.Manual("", f, "narration data of the old console is not tied to an organization: run again with -voice-org <org>")
			}
		}
		return nil
	}
	var set consoleVoiceSettings
	if hasSettings {
		r.Doc(r.VoiceOrg, consoleSettingsFile, &set)
		if err := importConsoleSettings(r, set); err != nil {
			return err
		}
	}
	if hasJobs {
		return importConsoleJobs(r, set.Bucket)
	}
	return nil
}

func importConsoleSettings(r *consoleimport.Run, set consoleVoiceSettings) error {
	org := r.VoiceOrg
	if set.ShuttlePath != "" || set.PollMinutes != 0 {
		r.Manual(org, consoleSettingsFile, "narration project path and polling interval belong to the local voice-agent now: configure them there")
	}
	in := SettingsInput{}
	if b, err := cleanBucket(set.Bucket); err == nil && b != "" {
		in.Bucket = &b
	}
	if c, ok := r.Connection(org, set.Connection); ok {
		if u, err := normalizeBaseURL(c.BaseURL); err == nil && u != "" {
			in.BaseURL, in.IsProduction = &u, &c.IsProduction
		} else {
			r.Skipped(org, consoleSettingsFile, "the address of connection %q is not an https URL", consoleimport.Clip(c.ID, 60))
		}
	} else if set.Connection != "" {
		r.Manual(org, consoleSettingsFile, "publish connection %q is not among this organization's old connections: set the website address in the narration settings", consoleimport.Clip(set.Connection, 60))
	}
	if in.BaseURL == nil && in.Bucket == nil {
		return nil
	}
	d := docs{r.Svc}
	cur, err := d.load(org)
	if err != nil {
		return err
	}
	if cur.Saved {
		r.Skipped(org, consoleSettingsFile, "the organization already has narration settings")
		return nil
	}
	if !r.DryRun {
		if _, err := d.Save(r.P, org, in); err != nil {
			return r.Rejected(org, consoleSettingsFile, err)
		}
	}
	r.Imported(org, consoleSettingsFile, "narration settings (website address / audition bucket); the admin token is not migrated")
	return nil
}

func importConsoleJobs(r *consoleimport.Run, bucket string) error {
	org := r.VoiceOrg
	var jobs []consoleVoiceJob
	if !r.Doc(org, consoleJobsFile, &jobs) {
		return nil
	}
	if r.DB == nil {
		return consoleimport.ErrNoDB
	}
	db := jobDB{r.DB}
	// 清單依寫入順序排(新的在前),所以舊的先寫
	slices.SortStableFunc(jobs, func(a, b consoleVoiceJob) int { return a.CreatedAt.Compare(b.CreatedAt.Time) })
	imported, existing := 0, 0
	for _, old := range jobs {
		source := consoleJobsFile + " " + old.ID
		state, note, ok := consoleState(old.State)
		if !ok {
			r.Skipped(org, source, "unfinished job (%s): submit it again", consoleimport.Clip(old.State, 30))
			continue
		}
		if old.ID == "" || old.CreatedAt.IsZero() {
			r.Skipped(org, source, "missing id or creation time")
			continue
		}
		j := consoleJob(old, bucket, state, note)
		j.Org = org
		found, err := db.exists(r.Ctx, j.ID)
		if err != nil {
			return err
		}
		if found {
			existing++
			continue
		}
		if !r.DryRun {
			if j.RequestedBy, err = r.Actor(org, old.By); err != nil {
				return err
			}
			if _, err := db.importFinished(r.Ctx, j); err != nil {
				return fmt.Errorf("%s: %w", source, err)
			}
		}
		imported++
	}
	if existing > 0 {
		r.Skipped(org, consoleJobsFile, "%d job(s) already imported", existing)
	}
	if imported > 0 {
		r.Imported(org, consoleJobsFile, "%d finished job(s) as history", imported)
		if !r.DryRun {
			r.Svc.Audit(r.P, "voice.job.import", org, map[string]any{"jobs": imported})
		}
	}
	return nil
}

// consoleJob 舊工作 → 工作表的一列(RequestedBy 由呼叫端解析)
func consoleJob(old consoleVoiceJob, bucket, state, note string) *Job {
	script := strings.Join(old.Scripts, ", ")
	if old.All {
		script = "(all scripts)"
	}
	updated := old.UpdatedAt
	if updated.IsZero() {
		updated = old.CreatedAt
	}
	message := "imported from the old console as " + old.ID
	for _, s := range []string{note, old.Error, old.PublishedTo} {
		if s != "" {
			message += "; " + s
		}
	}
	j := &Job{
		ID:   consoleimport.StableID("voice", old.ID, old.CreatedAt.String()),
		Kind: kindBatch, State: state, Script: consoleimport.Clip(script, maxScriptLen),
		Options: consoleOptions(old), Message: cleanText(message, maxMessageRunes),
		CreatedAt: old.CreatedAt, UpdatedAt: updated, Result: consoleResult(old, bucket),
	}
	if state == statePublished {
		j.PublishedAt = old.PublishedAt
	}
	return j
}

// consoleOptions 舊工作的參數原樣記下;腳本清單太長就不帶
func consoleOptions(old consoleVoiceJob) json.RawMessage {
	o := map[string]any{"importedFrom": "omixor-console", "legacyId": old.ID, "all": old.All}
	if old.Limit != nil {
		o["limit"] = *old.Limit
	}
	o["scripts"] = old.Scripts
	b, _ := json.Marshal(o)
	if len(b) > maxOptionsBytes {
		delete(o, "scripts")
		b, _ = json.Marshal(o)
	}
	return b
}

// consoleResult 紀錄(含變動的檔案)與可以試聽的新音檔;什麼都沒有回 nil
func consoleResult(old consoleVoiceJob, bucket string) *Result {
	res := &Result{Files: []File{}, Audio: []Audio{}}
	var log strings.Builder
	for _, l := range old.Log {
		fmt.Fprintf(&log, "%s %s\n", l.Date.String(), l.Text)
	}
	for _, c := range old.Changes {
		publish := c.Publish
		if publish == "" {
			publish = "not published"
		}
		fmt.Fprintf(&log, "changed file %s: %d new clip(s), publish: %s\n", c.Path, len(c.Added), publish)
		for _, a := range c.Added {
			url := "https://" + audioHost + "/" + bucket + "/" + a.File
			if bucket != "" && len(res.Audio) < maxAudio && validAudioURL(url) {
				res.Audio = append(res.Audio, Audio{Segment: cleanText(a.Text, 200), URL: url, Seconds: float64(max(a.Ms, 0)) / 1000})
			}
		}
	}
	// 超過上限時留最後面的(失敗原因通常在結尾)
	res.Log = log.String()
	if len(res.Log) > maxLogBytes {
		res.Log = strings.ToValidUTF8(res.Log[len(res.Log)-maxLogBytes:], "")
	}
	if res.Log == "" && len(res.Audio) == 0 {
		return nil
	}
	return res
}
