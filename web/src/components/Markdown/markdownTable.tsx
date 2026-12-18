// Markdown 表格的版面:兩套 Markdown 顯示共用。解析在 markdownTableParse.ts。
import type { ReactNode } from "react";
import css from "./Markdown.module.css";
import type { Table } from "./markdownTableParse";

export { parseTable, type Table } from "./markdownTableParse";

/** 表格版面:表頭粗體、每列下面一條淺色分隔線、太寬時橫向捲動;儲存格內容由 cell 畫(行內程式碼、粗體等) */
export function MdTable({ table, cell }: { table: Table; cell: (text: string, key: string) => ReactNode }) {
  return (
    <div className={css.tableWrap}>
      <table className={css.table}>
        <thead>
          <tr>{table.head.map((h, c) => <th key={c} style={{ textAlign: table.align[c] }}>{cell(h, `h${c}-`)}</th>)}</tr>
        </thead>
        <tbody>
          {table.rows.map((r, ri) => (
            <tr key={ri}>{r.map((t, c) => <td key={c} style={{ textAlign: table.align[c] }}>{cell(t, `r${ri}c${c}-`)}</td>)}</tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
