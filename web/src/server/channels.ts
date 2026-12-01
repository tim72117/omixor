// 訊息頻道 → 核心 REST /api/orgs/{org}/channels。
// 頻道、已讀、成員都是呼叫者(網頁登入的人)的身分;規則在核心 service/channel.go。
import type { Channel, ChannelPage, ChannelsView } from "../models/domain.ts";
import { changed, client, get, post } from "./client.ts";
import { pick, query, seg } from "./args.ts";
import { listQuery } from "./query.ts";
import { toMembers } from "./members.ts";

const channel = (c: any): Channel => ({ ...c, members: c?.members ?? [], unread: c?.unread ?? 0 });
const one = (id: string, rest = "") => `/channels/${seg(id)}${rest}`;

export async function listChannels(): Promise<Channel[]> {
  const l = await get("/channels");
  return Array.isArray(l) ? l.map(channel) : [];
}

/** 側邊欄的未讀數:{ channels: n }(沒有未讀是空的) */
export async function channelBadges(): Promise<Record<string, number>> {
  const n = (await listChannels()).reduce((sum, c) => sum + c.unread, 0);
  return n ? { channels: n } : {};
}

/** 對話頁:我的頻道、我的節點、組織成員(actors 的使用者)與角色 */
export async function channelOverview(): Promise<ChannelsView> {
  const [channels, actors, agents] = await Promise.all([listChannels(), get("/actors?kind=user"), get("/agents")]);
  return { org: "", me: "user:" + client().self().toLowerCase(), channels, members: toMembers(actors), agents: agents ?? [] };
}
export const channelsQuery = listQuery("channels", channelOverview);

/** issueId:Issue 的對話頻道;核心保證一個 Issue 只有一個頻道(已有就回傳那個,看不到 409,Issue 不存在或在受限專案 404) */
export type NewChannel = { name: string; topic?: string; issueId?: string; members?: string[] };
export const createChannel = (input: NewChannel) => changed(post("/channels", pick(input, ["name", "topic", "issueId", "members"])).then(channel));
export const updateChannel = (id: string, change: { name?: string; topic?: string }) => changed(post(one(id), pick(change, ["name", "topic"])).then(channel));
export const changeChannelMembers = (id: string, change: { add?: string[]; remove?: string[] }) =>
  changed(post(one(id, "/members"), pick(change, ["add", "remove"])).then(channel));

export async function channelMessages(id: string, page: { since?: string; before?: string; limit?: number }): Promise<ChannelPage> {
  const p = await get(one(id, "/messages" + query(page, ["since", "before", "limit"])));
  return { messages: p?.messages ?? [], hasMore: !!p?.hasMore };
}

export const postMessage = (id: string, text: string) => changed(post(one(id, "/messages"), { text }));
/** 算寫入:要更新未讀數 */
export const markChannelRead = (id: string, upTo: string) => changed(post(one(id, "/read"), { upTo }));
