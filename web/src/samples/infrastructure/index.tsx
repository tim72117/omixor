// 伺服器與服務的範例分頁:服務、伺服器、服務地圖,以及頁首的健康摘要。復原方式見 ../README.md。
// 掛回去時放在 InfrastructureView 的 OmixorProvider 裡面。
import { useEffect, useState } from "react";
import { SIcon } from "../../components/SIcon";
import { useOmixor } from "../../lib/directory";
import { useList } from "../../lib/hooks";
import type { Server } from "../../models";
import { InfraMapTab } from "./InfraMapTab";
import { InfraServersTab } from "./InfraServersTab";
import { InfraServicesTab } from "./InfraServicesTab";

export const SAMPLE_INFRA_TABS = [{ value: "services", label: "服務" }, { value: "servers", label: "伺服器" }, { value: "map", label: "服務地圖" }];

export function SampleInfraSummary() {
  const o = useOmixor();
  const [servers] = useList<Server>("servers");
  const badSvc = o.services.filter((s) => s.health !== "healthy").length;
  const badSrv = servers.filter((s) => s.health !== "healthy").length;
  return (
    <div className={"row muted ellipsis gap10"}>
      <span className="row gap4"><SIcon name="square.stack.3d.up" size={12} />{o.services.length} 個服務</span>
      <span className="row gap4"><SIcon name="server.rack" size={12} />{servers.length} 台主機</span>
      {badSvc + badSrv > 0 ? <span className={"row gap4 c-warn"}><SIcon name="exclamationmark.triangle.fill" size={12} color="orange" />{badSvc} 個服務、{badSrv} 台主機需要注意</span>
        : o.services.length > 0 && <span className={"row gap4 c-ok"}><SIcon name="checkmark.circle.fill" size={12} color="green" />全部正常</span>}
    </div>
  );
}

/** focusId 可能是服務或主機的 id(其他頁跳過來時) */
export function SampleInfraTab({ tab, setTab, focusId, clearFocus }: { tab: string; setTab: (t: string) => void; focusId?: string; clearFocus: () => void }) {
  const o = useOmixor();
  const [servers, , serversReady] = useList<Server>("servers");
  const [selectedService, setSelectedService] = useState<string>();
  const [selectedServer, setSelectedServer] = useState<string>();
  const openServer = (id: string) => { setSelectedServer(id); setTab("servers"); };
  const openService = (id: string) => { setSelectedService(id); setTab("services"); };

  useEffect(() => {
    if (!focusId) return;
    if (o.service(focusId)) { openService(focusId); clearFocus(); }
    else if (servers.some((s) => s.id === focusId)) { openServer(focusId); clearFocus(); }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focusId, o.services.length, serversReady]);

  if (tab === "servers") return <InfraServersTab selection={selectedServer} setSelection={setSelectedServer} servers={servers} onOpenService={openService} />;
  if (tab === "map") return <InfraMapTab selection={selectedService} setSelection={setSelectedService} onOpenService={openService} />;
  return <InfraServicesTab selection={selectedService} setSelection={setSelectedService} servers={servers} onOpenServer={openServer} />;
}
