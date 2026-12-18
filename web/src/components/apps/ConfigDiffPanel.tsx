import { memo } from "react";

import type { ConfigDiff } from "@/lib/delivery";
import { useI18n } from "@/lib/i18n";

/** Displays a structured diff of image, runtime, env, secret, and scope changes between config versions. */
export const ConfigDiffPanel = memo(function ConfigDiffPanel({ diff }: { diff: ConfigDiff }) {
  const { t } = useI18n();
  const runtime = diff.runtime ?? [];
  const envAdded = diff.env?.added ?? [];
  const envChanged = diff.env?.changed ?? [];
  const envRemoved = diff.env?.removed ?? [];
  const secAdded = diff.secrets?.added ?? [];
  const secChanged = diff.secrets?.changed ?? [];
  const secRemoved = diff.secrets?.removed ?? [];
  const secUnavailable = diff.secrets?.unavailable ?? [];
  const scopeAdded = diff.scope?.added ?? [];
  const scopeRemoved = diff.scope?.removed ?? [];

  const empty =
    runtime.length === 0 &&
    !diff.image &&
    envAdded.length === 0 &&
    envChanged.length === 0 &&
    envRemoved.length === 0 &&
    secAdded.length === 0 &&
    secChanged.length === 0 &&
    secRemoved.length === 0 &&
    secUnavailable.length === 0 &&
    scopeAdded.length === 0 &&
    scopeRemoved.length === 0;

  if (empty) {
    return <div className="py-2 text-center text-micro text-ink-3">{t("apps.config.diffEmpty")}</div>;
  }

  const fmt = (value: unknown) => {
    if (value === undefined || value === null) return "—";
    if (typeof value === "string") return value;
    if (typeof value === "number" || typeof value === "boolean") return String(value);
    return JSON.stringify(value, null, 2);
  };
  const isMultiline = (value: unknown) => value !== null && typeof value === "object";

  return (
    <div className="flex flex-col gap-2.5 border-t border-line-soft pt-2.5 font-mono text-micro">
      {diff.image ? (
        <div className="flex flex-col gap-1">
          <span className="font-sans font-medium text-ink-3">{t("apps.config.diffImage")}</span>
          <div className="break-words rounded-xs bg-surface-2 px-2 py-1 text-ink-2">
            {fmt(diff.image.from)} → {fmt(diff.image.to)}
          </div>
        </div>
      ) : null}

      {runtime.length > 0 ? (
        <div className="flex flex-col gap-1">
          <span className="font-sans font-medium text-ink-3">{t("apps.config.diffRuntime")}</span>
          {runtime.map((item) => {
            const structured = isMultiline(item.from) || isMultiline(item.to);
            return structured ? (
              <div key={item.field} className="flex flex-col gap-1 rounded-xs bg-surface-2 px-2.5 py-2 text-ink-2">
                <span className="font-semibold text-ink">{item.field}</span>
                <div className="grid grid-cols-1 gap-1.5 sm:grid-cols-2">
                  <pre className="m-0 overflow-x-auto whitespace-pre-wrap break-words rounded-xs bg-surface px-2 py-1 text-[11px] leading-relaxed text-ink-3">
                    {fmt(item.from)}
                  </pre>
                  <pre className="m-0 overflow-x-auto whitespace-pre-wrap break-words rounded-xs bg-surface px-2 py-1 text-[11px] leading-relaxed text-ink">
                    {fmt(item.to)}
                  </pre>
                </div>
              </div>
            ) : (
              <div key={item.field} className="break-words rounded-xs bg-surface-2 px-2 py-1 text-ink-2">
                <span className="font-semibold text-ink">{item.field}:</span> {fmt(item.from)} → {fmt(item.to)}
              </div>
            );
          })}
        </div>
      ) : null}

      {envAdded.length + envChanged.length + envRemoved.length > 0 ? (
        <div className="flex flex-col gap-1">
          <span className="font-sans font-medium text-ink-3">{t("apps.config.diffEnv")}</span>
          {envAdded.map((item) => (
            <div key={`+${item.key}`} className="break-all rounded-xs bg-ok-bg px-2 py-1 text-ok">
              +{item.key}={item.value}
            </div>
          ))}
          {envChanged.map((item) => (
            <div key={`~${item.key}`} className="break-all rounded-xs bg-surface-2 px-2 py-1 text-ink-2">
              ~{item.key}: {item.from} → {item.to}
            </div>
          ))}
          {envRemoved.map((item) => (
            <div key={`-${item.key}`} className="break-all rounded-xs bg-err-bg px-2 py-1 text-err">
              -{item.key}={item.value}
            </div>
          ))}
        </div>
      ) : null}

      {secAdded.length + secChanged.length + secRemoved.length + secUnavailable.length > 0 ? (
        <div className="flex flex-col gap-1">
          <span className="font-sans font-medium text-ink-3">{t("apps.config.diffSecrets")}</span>
          {secAdded.map((item) => (
            <div key={`+s:${item.key}`} className="rounded-xs bg-ok-bg px-2 py-1 text-ok">
              +{item.key} ({t("apps.config.diffSecretVersion", { version: item.secret_version })})
            </div>
          ))}
          {secChanged.map((item) => (
            <div key={`~s:${item.key}`} className="rounded-xs bg-surface-2 px-2 py-1 text-ink-2">
              ~{item.key} ({t("apps.config.diffSecretRotate", { from: item.from_version, to: item.to_version })})
            </div>
          ))}
          {secRemoved.map((item) => (
            <div key={`-s:${item.key}`} className="rounded-xs bg-err-bg px-2 py-1 text-err">
              -{item.key}
            </div>
          ))}
          {secUnavailable.length > 0 ? (
            <div className="rounded-xs bg-warn-bg px-2 py-1 text-warn">
              {t("apps.config.diffUnavailable", { keys: secUnavailable.join(", ") })}
            </div>
          ) : null}
        </div>
      ) : null}

      {scopeAdded.length + scopeRemoved.length > 0 ? (
        <div className="flex flex-col gap-1">
          <span className="font-sans font-medium text-ink-3">{t("apps.config.diffScope")}</span>
          {scopeAdded.map((id) => (
            <div key={`+sc:${id}`} className="rounded-xs bg-ok-bg px-2 py-1 text-ok">+{id}</div>
          ))}
          {scopeRemoved.map((id) => (
            <div key={`-sc:${id}`} className="rounded-xs bg-err-bg px-2 py-1 text-err">-{id}</div>
          ))}
        </div>
      ) : null}
    </div>
  );
});
