// 頻道新增 / 設定表單的純邏輯(ChannelsView 的 ChannelForm;contract/channelModel.test.ts)。
export type ChannelSettings = { name: string; topic: string; members: string[] };

/** 勾選的成員,加上「其他成員」欄位手打的(逗號或空白分隔) */
export const wantedMembers = (checked: string[], extra: string): string[] =>
  [...checked, ...extra.split(/[,,\s]+/).map((x) => x.trim()).filter(Boolean)];

/**
 * 使用者改了什麼。base 是打開設定那一刻的頻道,不能拿即時的比:
 * 開著視窗時別人加的成員、改的名稱與主題,會被當成是這裡要移除或改回去的。
 */
export function channelChanges(base: ChannelSettings, form: ChannelSettings & { extra: string }) {
  const name = form.name.trim(), topic = form.topic.trim();
  return {
    patch: { ...(name !== base.name ? { name } : {}), ...(topic !== base.topic ? { topic } : {}) },
    add: wantedMembers(form.members, form.extra).filter((n) => !base.members.includes(n)),
    remove: base.members.filter((n) => !form.members.includes(n)),
  };
}
