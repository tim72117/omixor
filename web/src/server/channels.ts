// 訊息頻道(view channels、channel_*)→ 核心 REST /api/orgs/{org}/channels。給 adapter.ts 用。
// 頻道、已讀、成員都是呼叫者(網頁登入的人)的身分;規則在核心 service/channel.go。
import type { Call } from "./adapter.ts";
import { pick, query, seg, type Args } from "./args.ts";
import { toMembers } from "./members.ts";

/** 會改資料的名稱(adapter.ts 的 WRITES;channel_read 也算:要更新未讀數) */
export const CHANNEL_WRITES = ["channel_create", "channel_update", "channel_members", "channel_post", "channel_read"];

const channel = (c: any) => ({ ...c, members: c?.members ?? [], unread: c?.unread ?? 0 });
const channels = (l: any) => (Array.isArray(l) ? l.map(channel) : []);

/** 側邊欄的未讀數:{ channels: n }(沒有未讀是空的) */
export async function channelBadges(call: Call): Promise<Record<string, number>> {
  const n = channels(await call.get("/channels")).reduce((sum, c) => sum + c.unread, 0);
  return n ? { channels: n } : {};
}

/** view channels:我的頻道、我的節點、組織成員(actors 的使用者)與角色。不認得的名稱回 undefined */
export async function channelsView(call: Call, name: string, self: string): Promise<unknown> {
  if (name !== "channels") return undefined;
  const [list, actors, agents] = await Promise.all([call.get("/channels"), call.get("/actors?kind=user"), call.get("/agents")]);
  return { org: "", me: "user:" + self.toLowerCase(), channels: channels(list), members: toMembers(actors), agents: agents ?? [] };
}

/** 不認得的名稱回 undefined */
export async function channelTool(call: Call, name: string, args: Args): Promise<unknown> {
  const one = (rest = "") => `/channels/${seg(args.id)}${rest}`;
  switch (name) {
    // issueId:Issue 的對話頻道;核心保證一個 Issue 只有一個頻道(已有就回傳那個,看不到 409,Issue 不存在或在受限專案 404)
    case "channel_create": return channel(await call.post("/channels", pick(args, ["name", "topic", "issueId", "members"])));
    case "channel_update": return channel(await call.post(one(), pick(args, ["name", "topic"])));
    case "channel_members": return channel(await call.post(one("/members"), pick(args, ["add", "remove"])));
    case "channel_messages": {
      const p = await call.get(one("/messages" + query(args, ["since", "before", "limit"])));
      return { messages: p?.messages ?? [], hasMore: !!p?.hasMore };
    }
    case "channel_post": return call.post(one("/messages"), pick(args, ["text"]));
    case "channel_read": return call.post(one("/read"), pick(args, ["upTo"]));
  }
  return undefined;
}
