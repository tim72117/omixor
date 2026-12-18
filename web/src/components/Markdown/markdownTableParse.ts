// Markdown 表格(GFM)的解析:`| 欄 | 欄 |` 加 `| --- | :---: |` 分隔列。純函式,沒有畫面,測試用(contract/markdownTable.test.ts)。
export type Align = "left" | "center" | "right" | undefined;
export type Table = { head: string[]; align: Align[]; rows: string[][] };

/** 一列切成儲存格:去掉頭尾的 |,用沒跳脫的 | 分欄(和 GitHub 一樣,反引號裡的 | 也會分欄);\| 是字面的 | */
export function splitRow(line: string): string[] {
  let s = line.trim();
  if (s.startsWith("|")) s = s.slice(1);
  if (s.endsWith("|") && !s.endsWith("\\|")) s = s.slice(0, -1);
  const cells: string[] = [];
  let cur = "";
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    if (c === "\\" && s[i + 1] === "|") { cur += "|"; i++; continue; }
    if (c === "|") { cells.push(cur.trim()); cur = ""; continue; }
    cur += c;
  }
  cells.push(cur.trim());
  return cells;
}

const alignOf = (cell: string): Align => (cell.startsWith(":") ? (cell.endsWith(":") ? "center" : "left") : cell.endsWith(":") ? "right" : undefined);

/** 從 lines[i] 開始是不是表格(標題列加分隔列);是的話回傳表格與下一個要讀的行號 */
export function parseTable(lines: string[], i: number): { table: Table; next: number } | null {
  const first = lines[i], sep = lines[i + 1];
  if (first === undefined || sep === undefined || !first.includes("|") || !sep.includes("|")) return null;
  const head = splitRow(first), marks = splitRow(sep);
  if (marks.length !== head.length || !marks.every((m) => /^:?-+:?$/.test(m))) return null;
  const rows: string[][] = [];
  let j = i + 2;
  while (j < lines.length && lines[j].trim() && lines[j].includes("|") && !lines[j].trimStart().startsWith("```")) {
    const cells = splitRow(lines[j++]);
    rows.push(head.map((_, c) => cells[c] ?? ""));
  }
  return { table: { head, align: marks.map(alignOf), rows }, next: j };
}
