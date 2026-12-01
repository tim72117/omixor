// 事件詳情的「相關告警」卡(原本在 sections/incidents/IncDetail.tsx)。告警是範例資料(view alerts)。復原方式見 ../README.md。
import { useView } from "../sampleStubs";
import { Card } from "../../components/Card";
import { Icon } from "../../components/Icon";
import { rowButtonClass } from "../../components/RowButton";
import { canGo } from "../../features";
import { color } from "../../lib/color";
import { hm, tOrNow } from "../../lib/format";
import { go } from "../../lib/nav";
import { ALERT_STATE_LABEL, SEV_COLOR, arr, type Alert, type Incident } from "../../models";
import css from "../../sections/incidents/incidents.module.css";

export function RelatedAlerts({ inc }: { inc: Incident }) {
  const [alertsRaw] = useView<Alert[]>("alerts");
  const alerts = arr<Alert>(alertsRaw);
  const lo = tOrNow(inc.startedAt) - 3600000, hi = inc.resolvedAt ? tOrNow(inc.resolvedAt) : Date.now();
  const list = alerts
    .filter((a) => a.incidentId === inc.id || (!a.incidentId && inc.services.includes(a.service) && tOrNow(a.startedAt) >= lo && tOrNow(a.startedAt) <= hi))
    .sort((a, b) => a.startedAt.localeCompare(b.startedAt));
  return (
    <Card title="相關告警" subtitle={list.length ? `${list.length} 則` : undefined}>
      {list.length === 0 ? <span className="muted">沒有關聯的告警</span> : (
        <div className={"col " + css.gap2}>
          {list.map((a) => (
            <button key={a.id} className={rowButtonClass + " " + css.top} title="到「監控與告警」查看" onClick={canGo("monitoring") ? () => go("monitoring", a.id) : undefined}>
              <Icon name={a.state === "firing" ? "bell.badge.fill" : "bell"} size={13} color={color(SEV_COLOR[a.severity])} />
              <span className={"col grow " + css.gap2}>
                <span>{a.title}</span>
                <span className="caption muted">{ALERT_STATE_LABEL[a.state]} · {hm(a.startedAt)} · <span className="num">{a.value}</span></span>
              </span>
              <Icon name="chevron.right" size={10} className="faint" />
            </button>
          ))}
        </div>
      )}
    </Card>
  );
}
