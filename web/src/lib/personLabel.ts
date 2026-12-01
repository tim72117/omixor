/** 下拉選單的人名:有角色才加括號(組織的人員清單沒有角色資料) */
export const personLabel = (p: { name: string; role?: string }): string => (p.role ? `${p.name}(${p.role})` : p.name);
