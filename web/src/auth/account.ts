// 目前使用者與伺服器支援的功能(server/account.ts)
export type Account = {
  /** 目前操作的使用者 handle(比對 assigneeActor 判斷是不是我) */
  self: string;
  /** 支援的功能代號(能力偵測) */
  features: string[];
};
