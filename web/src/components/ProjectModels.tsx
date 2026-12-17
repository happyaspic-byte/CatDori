import { useState } from "react";
import { X } from "lucide-react";
import { useDashboard } from "../context.ts";
import { useLocale } from "../locale.tsx";
import { matches } from "../domain.ts";
import { CheckField, Paged, SearchBox } from "./UI.tsx";

export function ProjectModels({ limited, setLimited, selected, toggle }: {
  limited: boolean; setLimited: (value: boolean) => void; selected: string[]; toggle: (id: string) => void;
}) {
  const { all } = useDashboard();
  const { t } = useLocale();
  const [query, setQuery] = useState("");
  // One selection per provider/id, even when several workers advertise it.
  // Preserve saved IDs through catalog refreshes and worker outages.
  const models = new Map(all.models.map(m => [m.id, m.name]));
  const items = limited ? [...models.keys()].filter(id => matches(query, id, models.get(id))).sort() : [];
  return <div className="project-models stack small">
    <CheckField label={t("선택한 모델만 사용", "Use only selected models")} checked={limited} set={setLimited}
      hint={limited
        ? t("자동 선택 시 역할에 맞는 허용 모델을 우선하고, 없으면 선택한 순서대로 배정합니다. 재시도도 이 목록으로 제한하며 컨텍스트 압축은 꺼집니다.",
          "Auto prefers an allowed role model, then rotates in selection order. Retries stay within this list. Context compaction is disabled.")
        : t("현재 허브와 OMP의 모델 설정을 따릅니다.", "This project follows the hub and OMP model settings.")} />
    {limited && <fieldset>
      <legend>{t("허용 모델", "Allowed models")} <span className="count" aria-live="polite">{selected.length}</span></legend>
      {selected.length ? <div className="row wrap selected-models">
        {selected.map(id => <button type="button" key={id} className="tag"
          aria-label={t(id + " 선택 해제", "Remove " + id)} onClick={() => toggle(id)}>
          <span>{id}{!models.has(id) && t(" · 현재 미감지", " · Not detected")}</span><X size={13} />
        </button>)}
      </div> : <small>{t("모델을 하나 이상 선택하세요.", "Select at least one model.")}</small>}
      <div onKeyDown={event => { if (event.key === "Enter") event.preventDefault(); }}>
        <SearchBox label={t("공급자, 모델 이름 또는 ID 검색", "Search by provider, model name or ID")} value={query} set={setQuery} />
      </div>
      {items.length ? <div className="choice-list">
        <Paged items={items}>{visible => visible.map(id => {
          const name = models.get(id);
          return <CheckField key={id} label={name || id} hint={name && name !== id ? id : undefined}
            checked={selected.includes(id)} set={() => toggle(id)} />;
        })}</Paged>
      </div> : <small>{models.size ? t("검색 결과가 없습니다.", "No matching models.") :
        t("감지된 모델이 없습니다. 워커의 OMP 설정을 확인하세요.", "No models detected. Check the worker's OMP settings.")}</small>}
    </fieldset>}
  </div>;
}
