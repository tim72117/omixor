// 組織的整合憑證狀態(核心 GET /api/orgs/{org}/integrations/credentials;只有 metadata,沒有 token)。給 github.ts、gitlab.ts、gcp.ts 用。
// 組織管理員在畫面設定、刪除、重新驗證(org_credential_set / _delete / _test → POST credentials/{kind}[/delete|/test])。
// write-only:token、服務帳戶金鑰只往外送,核心沒有任何路由讀得回來;這裡的回傳也只留狀態欄位(不留下任何輸入)。
// 權限(組織管理員)、先驗證才存、沒有 OMIXOR_SECRET_KEY 回 503 都由核心判斷。
import type { Call } from "./adapter.ts";
import { ApiError } from "../lib/http.ts";
import { pick, seg, type Args } from "./args.ts";
import { pluginCredentialKind } from "../modules/registry.ts";

/** 核心內建登記的三種(integrations 模組);其他種類由各 plugin 登記(WebPlugin.credentialKinds) */
export type CredentialKind = "github" | "gitlab" | "gcp";

/** 一種平台的憑證狀態(沒設定時只有 kind 與 configured = false) */
export type OrgCredential = {
  kind: string; configured: boolean; method?: string; account?: string; hint?: string; scopes?: string[];
  checkedAt?: string | null; checkError?: string; updatedAt?: string | null;
  /** 瀏覽器授權(method = oauth)失效,要重新授權 */
  needsReauth?: boolean;
};

/** 三種平台的狀態(核心沒回的那種 = 沒設定) */
export async function credentialStates(call: Call): Promise<Record<CredentialKind, OrgCredential>> {
  const list: OrgCredential[] = (await call.get("/integrations/credentials")) ?? [];
  const of = (kind: CredentialKind): OrgCredential => list.find((c) => c.kind === kind) ?? { kind, configured: false };
  return { github: of("github"), gitlab: of("gitlab"), gcp: of("gcp") };
}

/** 會改資料的名稱(adapter.ts 的 WRITES) */
export const CREDENTIAL_WRITES = ["org_credential_set", "org_credential_delete", "org_credential_test"];

// *_app:瀏覽器授權要用的應用程式(client id 與 secret 的 JSON,見 connect.ts)
const APP_KINDS = ["github_app", "gitlab_app", "gcp_app"];
const KINDS: string[] = ["github", "gitlab", "gcp", ...APP_KINDS];
const BUILTIN_LABELS: Record<string, string> = { github: "GitHub", gitlab: "GitLab", gcp: "Google Cloud", github_app: "GitHub App", gitlab_app: "GitLab 應用程式", gcp_app: "Google OAuth 用戶端" };

/** 畫面上的名稱(內建三種或 plugin 登記的;都沒有就用 kind 本身) */
export const credentialLabel = (kind: string): string => BUILTIN_LABELS[kind] ?? pluginCredentialKind(kind)?.label ?? kind;

/** 輸入欄位:gcp 與宣告 serviceAccountJson 的種類貼 JSON,其他是一行 token */
export const credentialField = (kind: string): "token" | "serviceAccountJson" => (kind === "gcp" ? "serviceAccountJson" : pluginCredentialKind(kind)?.field ?? "token");
const STATUS_FIELDS = ["kind", "method", "configured", "account", "hint", "scopes", "checkedAt", "checkError", "updatedAt", "needsReauth"];

/** 設定憑證送給核心的 body:GitHub、GitLab 是 PAT(token),GCP 是服務帳戶金鑰 JSON(字串),plugin 的種類照它登記的 method 與欄位。只放這個種類用得到的欄位 */
export function credentialBody(kind: string, args: Args): Args {
  if (kind === "gcp") return { method: "service_account", serviceAccountJson: String(args.serviceAccountJson ?? "").trim() };
  if (APP_KINDS.includes(kind)) return { method: "client_secret", serviceAccountJson: String(args.serviceAccountJson ?? "").trim() };
  const spec = pluginCredentialKind(kind);
  if (spec?.field === "serviceAccountJson") return { method: spec.method, serviceAccountJson: String(args.serviceAccountJson ?? "").trim() };
  const token = String(args.token ?? "").trim();
  return { method: spec?.methodOf?.(token) ?? spec?.method ?? "pat", token };
}

function kindOf(args: Args): string {
  if (typeof args.kind !== "string" || !(KINDS.includes(args.kind) || pluginCredentialKind(args.kind))) throw new ApiError("不認得的憑證種類", 400);
  return args.kind;
}

// 應用程式憑證的格式錯誤(core/modules/integrations/oauth_app.go 的 data.reason)。畫面是分開的欄位,不提 JSON
export const APP_ERRORS: Record<string, string> = {
  format: "內容的格式不對,或太長。請重新輸入 client id 與 client secret。",
  clientId: "Client ID 的格式不對:4 到 200 個英數字、點、底線或連字號。請從平台的應用程式頁面複製。",
  githubApp: "這不是 GitHub App 的 Client ID(應該以 Iv 開頭)。不支援 OAuth App,因為它的權限沒辦法限成唯讀。",
  secretLength: "Client secret 的長度不對(8 到 256 個字元),請確認有複製完整。",
  secretChars: "Client secret 不能包含空白或換行,請重新複製。",
  baseUrlUnused: "只有 GitLab 需要填伺服器網址。",
  baseUrl: "GitLab 網址要是 https 開頭的伺服器位址,例如 https://gitlab.example.com;用 gitlab.com 就留空。",
};

/** 應用程式憑證的格式錯誤換成中文(欄位沒填對);其他錯誤原樣丟出 */
function appCredentialError(e: unknown): never {
  if (e instanceof ApiError && e.data?.code === "oauthAppInvalid") {
    throw new ApiError(APP_ERRORS[e.data.reason] ?? APP_ERRORS.format, e.status, e.data);
  }
  throw e;
}

/** 不認得的名稱回 undefined。回傳只有狀態(pick),不帶任何送出去的內容 */
export async function credentialTool(call: Call, name: string, args: Args): Promise<unknown> {
  const status = (r: any) => pick(r ?? {}, STATUS_FIELDS);
  switch (name) {
    case "org_credential_set": {
      const kind = kindOf(args);
      return status(await call.post(`/integrations/credentials/${seg(kind)}`, credentialBody(kind, args)).catch(appCredentialError));
    }
    case "org_credential_delete": return status(await call.post(`/integrations/credentials/${seg(kindOf(args))}/delete`));
    case "org_credential_test": return status(await call.post(`/integrations/credentials/${seg(kindOf(args))}/test`));
  }
  return undefined;
}

/** 失敗的說明:沒有加密金鑰(503)講清楚是伺服器維運要設;其他用核心的固定句子 */
export function credentialErrorText(e: unknown): string {
  const status = (e as any)?.status;
  const msg = String((e as any)?.message ?? e);
  if (status === 503 && msg.includes("OMIXOR_SECRET_KEY")) return "這台伺服器還沒設定憑證加密金鑰(OMIXOR_SECRET_KEY),不能儲存憑證。請伺服器管理員設定後再試。";
  if (status === 413) return "內容太大,請確認貼的是 token 或服務帳戶金鑰檔";
  return msg;
}

/** 輸入欄位旁的說明:gcp 是服務帳戶金鑰,plugin 的種類用它登記的 inputLabel,其他是個人存取權杖 */
export const credentialInputLabel = (kind: string): string => (kind === "gcp" ? "服務帳戶金鑰(JSON)" : pluginCredentialKind(kind)?.inputLabel ?? "個人存取權杖(PAT)");

/** JSON 輸入框的提示(內容不回顯):gcp 是服務帳戶金鑰,plugin 的種類用它登記的 placeholder */
export const credentialPlaceholder = (kind: string): string =>
  `${kind === "gcp" ? "貼上服務帳戶金鑰的 JSON" : pluginCredentialKind(kind)?.placeholder ?? "貼上 JSON"}(內容不會顯示)`;

/** 一個種類的憑證狀態(plugin 用;沒設定時只有 kind 與 configured = false) */
export async function credentialState(call: Call, kind: string): Promise<OrgCredential> {
  const list: OrgCredential[] = (await call.get("/integrations/credentials")) ?? [];
  return list.find((c) => c.kind === kind) ?? { kind, configured: false };
}
