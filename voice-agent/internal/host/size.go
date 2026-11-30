package host

import (
	"encoding/json"
	"fmt"

	"omixor-voice-agent/internal/pipeline"
)

// checkSize 回報超過協定上限(總大小、檔案數、單檔)就不送
func checkSize(r pipeline.Report) error {
	if r.Result != nil {
		if len(r.Result.Files) > pipeline.MaxFiles {
			return fmt.Errorf("回報有 %d 個檔案,超過 %d", len(r.Result.Files), pipeline.MaxFiles)
		}
		for _, f := range r.Result.Files {
			if len(f.After) > pipeline.MaxFileBytes {
				return fmt.Errorf("%s 超過單檔上限 %d KiB", f.Path, pipeline.MaxFileBytes>>10)
			}
		}
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(b) > pipeline.MaxBodyBytes {
		return fmt.Errorf("回報 %d 位元組,超過上限 %d", len(b), pipeline.MaxBodyBytes)
	}
	return nil
}
