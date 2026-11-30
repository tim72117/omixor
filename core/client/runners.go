package client

import "omixor-core/service"

// SyncRunner omixor-runner 回報狀態與執行紀錄,取回待執行的指令。舊 server 沒有這個路由(404)
func (c *Client) SyncRunner(org, runnerID string, in service.RunnerSyncInput) (*service.RunnerSyncResult, error) {
	var r service.RunnerSyncResult
	return &r, c.Do("POST", "/api/orgs/"+esc(org)+"/runners/"+esc(runnerID)+"/sync", in, &r)
}
