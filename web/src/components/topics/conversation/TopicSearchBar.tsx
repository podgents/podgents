import { useRef } from "react";
import { ChevronDown, ChevronUp, CornerUpLeft, RotateCw, Search, X } from "lucide-react";
import type { SearchNavigation } from "@/hooks/useTopicMessageSearch";
import { useI18n } from "@/lib/i18n";
import { isImeComposing } from "@/lib/ime";

interface Props {
  query: string;
  navigation: SearchNavigation;
  onChange: (value: string) => void;
  onClose: () => void;
}

export function TopicSearchBar({ query, navigation, onChange, onClose }: Props) {
  const { t } = useI18n();
  const input = useRef<HTMLInputElement>(null);
  const { position, count, loading, failed, move, retry } = navigation;
  const button = "grid size-7 shrink-0 place-items-center rounded-md hover:bg-surface-3 hover:text-ink disabled:pointer-events-none disabled:opacity-40";
  return (
    <div className="search-box animate-rise" role="search" style={{ minWidth: 0, gap: 2, paddingInline: 6 }}>
      <Search className="mx-1.5 size-4 shrink-0" aria-hidden="true" />
      <input
        ref={input}
        autoFocus
        value={query}
        onChange={(event) => onChange(Array.from(event.target.value).slice(0, 200).join(""))}
        onKeyDown={(event) => {
          if (isImeComposing(event)) return;
          if (event.key === "Escape" || event.key === "Enter") {
            event.preventDefault();
            event.stopPropagation();
            if (event.key === "Escape") onClose();
            else if (failed) retry();
            else move(event.shiftKey ? -1 : 1);
          }
        }}
        placeholder={t("chat.search")}
        aria-label={t("chat.search")}
      />
      {query.trim() ? (
        <>
          <span className="mx-1 shrink-0 text-tiny tabular-nums" role="status">
            {failed ? t("chat.searchFailed") : loading ? "…" : count ? `${position}/${count}` : t("chat.searchEmpty")}
          </span>
          {failed ? (
            <button type="button" className={button} aria-label={t("error.retry")} title={t("error.retry")} onClick={retry}>
              <RotateCw className="size-4" />
            </button>
          ) : count ? (
            <>
              <button type="button" className={button} aria-label={t("chat.searchPrevious")} title={t("chat.searchPrevious")} disabled={count < 2} onClick={() => move(-1)}>
                <ChevronUp className="size-4" />
              </button>
              <button type="button" className={button} aria-label={t("chat.searchNext")} title={t("chat.searchNext")} disabled={count < 2} onClick={() => move(1)}>
                <ChevronDown className="size-4" />
              </button>
              <button type="button" className={button} aria-label={t("chat.searchReturn")} title={t("chat.searchReturn")} onClick={() => { onChange(""); input.current?.focus(); }}>
                <CornerUpLeft className="size-4" />
              </button>
            </>
          ) : null}
        </>
      ) : null}
      <button type="button" className={button} aria-label={t("common.close")} title={t("common.close")} onClick={onClose}>
        <X className="size-4" />
      </button>
    </div>
  );
}
