// 標題列的 3D 辦公室入口:有辦公室外掛時才出現,新分頁開檢視器(不輪詢、不跳錯誤)。
import { useQuery } from "../../api";
import { Icon } from "../../components/Icon";
import { officeLinkQuery } from "./api";

export default function OfficeButton() {
  const { data: link } = useQuery(officeLinkQuery);
  if (!link?.available) return null;
  return (
    <button className="btn link" title="3D 辦公室(新分頁)" onClick={() => { window.open(link.url, "_blank", "noopener"); }}>
      <Icon name="building.2" size={14} />
    </button>
  );
}
