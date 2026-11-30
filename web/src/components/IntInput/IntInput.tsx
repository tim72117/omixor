import { useState, type InputHTMLAttributes } from "react";
import { parseIntIn, settleIntIn } from "../../lib/intInput.ts";

type Props = Omit<InputHTMLAttributes<HTMLInputElement>, "value" | "onChange" | "onBlur" | "type" | "min" | "max"> & {
  /** NaN = 目前沒有可用的值(空的或超出範圍);呼叫端據此停用儲存 */
  value: number;
  min: number;
  max: number;
  onChange: (n: number) => void;
};

/**
 * 整數輸入框:畫面保留使用者打的字串(可以整個清掉再打),離開欄位才收進範圍。
 * value 只在掛載時讀一次;換成另一筆資料時由呼叫端用 key 重新掛載。原本就超出範圍的值只要沒動過就原樣保留。
 */
export function IntInput({ value, min, max, onChange, ...rest }: Props) {
  const [text, setText] = useState(Number.isFinite(value) ? String(value) : "");
  const [edited, setEdited] = useState(false);
  const change = (raw: string) => { setText(raw); setEdited(true); onChange(parseIntIn(raw, min, max) ?? NaN); };
  return (
    <input {...rest} type="number" min={min} max={max} value={text} aria-invalid={!Number.isFinite(value)}
      onChange={(e) => change(e.target.value)} onBlur={() => { const s = settleIntIn(text, min, max); if (edited && s !== text) change(s); }} />
  );
}
