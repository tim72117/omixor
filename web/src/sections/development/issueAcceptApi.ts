// Issue 的「接受」與「放回」(呼叫在 server/issues.ts)。規則、授權與可見性都由後端判斷,失敗時顯示後端的訊息。
// 送出的一律是 Issue 編號 key(見 issueAcceptModel.ts 的 acceptRef),不送內部 UUID。
// 舊伺服器(沒有接受功能)由能力偵測擋掉:畫面偵測不到 issue_accept 就不顯示按鈕。
import * as issues from "../../server/issues";
import { acceptRef } from "./issueAcceptModel";
import type { Issue } from "./issueModel";

/** 接受(你成為負責人、Issue 進行中)。已關閉的不能接受(後端也會擋) */
export const acceptIssue = (issue: Pick<Issue, "key">) => issues.acceptIssue(acceptRef(issue));

/** 放回(取消負責人、退回待處理) */
export const releaseIssue = (issue: Pick<Issue, "key">) => issues.releaseIssue(acceptRef(issue));
