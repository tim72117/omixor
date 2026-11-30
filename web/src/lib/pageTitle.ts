import { useEffect } from "react";

/** 這個畫面在的期間用 title 當分頁標題,離開時換回 omixor(登入頁、還沒有組織的畫面) */
export function usePageTitle(title: string) {
  useEffect(() => {
    document.title = title;
    return () => void (document.title = "omixor");
  }, [title]);
}
