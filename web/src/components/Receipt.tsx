import type { TestReceipt } from "../types.ts";
import { useLocale } from "../locale.tsx";
import { CopyButton, Meta } from "./UI.tsx";

export function Sha({ sha }: { sha: string }) {
  return sha ? <span className="row"><code>{sha}</code><CopyButton value={sha} /></span> : "—";
}

export function ReceiptDetails({ label, receipt }: { label: string; receipt: TestReceipt }) {
  const { t, num } = useLocale();
  const passed = receipt.passed && receipt.exit_code === 0;
  return <details className="advanced evidence-details">
    <summary>{label} · {passed ? t("통과", "Passed") : t("실패", "Failed")}</summary>
    <Meta items={[
      ["SHA", <Sha sha={receipt.sha} />],
      [t("종료 코드", "Exit code"), receipt.exit_code],
      [t("소요 시간", "Duration"), num(receipt.duration_ms) + " ms"],
      [t("출력 SHA256", "Output SHA256"), <Sha sha={receipt.output_sha256} />],
      [t("명령 SHA256", "Command SHA256"), <Sha sha={receipt.command_sha256} />],
    ]} />
  </details>;
}
