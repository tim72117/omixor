package importer_test

import (
	"testing"

	"omixor-core/consoleimport"
	"omixor-core/consoleimport/importer"
	"omixor-core/model"
)

const (
	chainJSON = `{"edges":[{"from":"user:tim@example.com","to":"agent:dev","label":"任務"}],"updatedAt":"2026-01-02T03:04:05Z"}`
	// CH-3 綁的 Issue 不在 server;訊息編號不從 1 開始(匯入後重新編號、已讀跟著換算)
	channelsJSON = `{
		"channels":[{"id":"CH-3","name":"build","topic":"","issueId":"ISS-9","members":["user:amy@example.com","agent:dev"],"createdBy":"user:tim@example.com","createdAt":"2026-01-02T03:04:05Z"}],
		"messages":[{"id":"M-4","channelId":"CH-3","author":"user:amy@example.com","text":"first","mentions":["agent:dev"],"at":"2026-01-02T03:04:05Z"},
			{"id":"M-7","channelId":"CH-3","author":"agent:dev","text":"second","mentions":[],"at":"2026-01-02T03:05:05Z"}],
		"reads":[{"channelId":"CH-3","member":"user:amy@example.com","lastRead":4,"at":"2026-01-02T03:06:05Z"}]}`
)

func orgData() *consoleimport.Data {
	return &consoleimport.Data{Docs: map[string][]byte{
		"orgs/o1/org-chain.json": []byte(chainJSON),
		"orgs/o1/channels.json":  []byte(channelsJSON),
	}}
}

func TestImportChainAndChannels(t *testing.T) {
	e := newEnv(t)
	const chain, channels = "orgs/o1/org-chain.json", "orgs/o1/channels.json"
	e.must(e.st.SaveMember(model.Member{Org: "o1", UserID: e.root.User.ID, Role: "admin", AddedAt: model.Now()}))

	// 角色還沒匯入:組織鏈整份拒絕(不會建立角色或成員);頻道照匯入前先在試跑指出缺的角色
	dry := e.run(e.root, orgData(), importer.Options{DryRun: true})
	expect(t, dry, consoleimport.Manual, channels, "agent:dev")
	expect(t, dry, consoleimport.Manual, channels+" CH-3", "without the binding")
	expect(t, dry, consoleimport.Imported, channels, "1 channel(s), 2 message(s)")
	if list, err := e.st.ListChannels("o1"); err != nil || len(list) != 0 {
		t.Fatalf("dry run wrote channels: %v %v", list, err)
	}
	rejected := e.run(e.root, &consoleimport.Data{Docs: map[string][]byte{chain: []byte(chainJSON)}}, importer.Options{})
	expect(t, rejected, consoleimport.Skipped, chain, "rejected by the server")

	e.must(e.st.SaveAgent("o1", model.Agent{ID: "dev", Name: "dev", Active: true, CreatedAt: model.Now()}))
	rep := e.run(e.root, orgData(), importer.Options{})
	expect(t, rep, consoleimport.Imported, chain, "1 organization chain edge(s)")
	expect(t, rep, consoleimport.Imported, channels, "1 channel(s), 2 message(s)")

	saved, err := e.svc.GetChain(e.root, "o1")
	e.must(err)
	if len(saved.Edges) != 1 || saved.Edges[0].To != "agent:dev" {
		t.Errorf("chain: %+v", saved.Edges)
	}
	list, err := e.st.ListChannels("o1")
	e.must(err)
	if len(list) != 1 || list[0].Name != "build" || list[0].IssueID != "" || len(list[0].Members) != 2 {
		t.Fatalf("channels: %+v", list)
	}
	msgs, _, err := e.st.ListChannelMessages("o1", list[0].ID, model.MessageQuery{Limit: 10})
	e.must(err)
	if len(msgs) != 2 || msgs[0].Text != "first" || msgs[0].Number() != 1 || msgs[1].Number() != 2 || len(msgs[0].Mentions) != 1 {
		t.Fatalf("messages: %+v", msgs)
	}
	reads, err := e.st.ChannelReads("o1", msgs[0].Author)
	e.must(err)
	if reads[list[0].ID].LastRead != 1 {
		t.Errorf("reads: %+v", reads)
	}

	// 重跑:不覆蓋、不重複
	again := e.run(e.root, orgData(), importer.Options{})
	expect(t, again, consoleimport.Skipped, chain, "already has")
	expect(t, again, consoleimport.Skipped, channels, "already has 1 channel(s)")
}

func TestImportChainAndChannelsNeedsOrgAdmin(t *testing.T) {
	e := newEnv(t)
	rep := e.run(e.member, orgData(), importer.Options{})
	expect(t, rep, consoleimport.Skipped, "orgs/o1", "not an admin")
	if list, err := e.st.ListChannels("o1"); err != nil || len(list) != 0 {
		t.Fatalf("non-admin wrote channels: %v %v", list, err)
	}
}
