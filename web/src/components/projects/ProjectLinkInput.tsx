import { useMemo, useState } from "react";
import { ChevronDown, Trash2 } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Popover, PopoverAnchor, PopoverContent } from "@/components/ui/popover";
import { useI18n } from "@/lib/i18n";

import { linkHost, linkPath } from "./projectLinks";

/**
 * A single shared link row: type a URL directly or pick one already recorded in the space.
 *
 * Candidates come from the space's link list (links saved by projects are added automatically)
 * and are filtered by fragment while typing; a newly typed URL joins the list on save, so other
 * projects can pick it next time.
 */
export function ProjectLinkInput({
  value,
  options,
  label,
  placeholder,
  onChange,
  onRemove,
}: {
  value: string;
  options: string[];
  label: string;
  placeholder?: string;
  onChange: (value: string) => void;
  onRemove: () => void;
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);

  const candidates = useMemo(() => {
    const typed = value.trim().toLowerCase();
    return options
      .filter((option) => option !== value)
      .filter((option) => !typed || option.toLowerCase().includes(typed))
      .slice(0, 6);
  }, [options, value]);
  const showCandidates = open && candidates.length > 0;

  return (
    <div className="flex items-center gap-1.5">
      <Popover open={showCandidates} onOpenChange={setOpen}>
        <PopoverAnchor asChild>
          <div className="relative min-w-0 flex-1">
            <Input
              value={value}
              inputMode="url"
              maxLength={2048}
              aria-label={label}
              placeholder={placeholder}
              onClick={() => setOpen(true)}
              onChange={(event) => {
                setOpen(true);
                onChange(event.target.value);
              }}
              onKeyDown={(event) => {
                if (event.key === "Escape") setOpen(false);
                if (event.key === "ArrowDown") setOpen(true);
              }}
              className="h-8 pr-7 font-mono text-mini"
            />
            {candidates.length > 0 ? (
              <ChevronDown
                className="ic pointer-events-none absolute right-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-4"
                aria-hidden="true"
              />
            ) : null}
          </div>
        </PopoverAnchor>
        <PopoverContent
          align="start"
          sideOffset={4}
          className="w-[var(--radix-popover-trigger-width)] min-w-[min(260px,calc(100vw-24px))] max-w-[calc(100vw-24px)] p-1"
          onOpenAutoFocus={(event) => event.preventDefault()}
          onCloseAutoFocus={(event) => event.preventDefault()}
        >
          <ul role="listbox" aria-label={t("projects.linkSuggestions")} className="m-0 flex list-none flex-col gap-0.5 p-0">
            {candidates.map((option) => (
              <li key={option} role="presentation">
                <button
                  type="button"
                  role="option"
                  aria-selected={false}
                  onMouseDown={(event) => event.preventDefault()}
                  onClick={() => {
                    onChange(option);
                    setOpen(false);
                  }}
                  className="flex w-full items-center gap-1.5 rounded-sm px-2 py-1.5 text-left transition-colors duration-150 hover:bg-surface-3 focus-visible:bg-surface-3 focus-visible:outline-none"
                >
                  <span className="max-w-[50%] flex-none truncate text-tiny text-ink-3">{linkHost(option)}</span>
                  <span className="truncate font-mono text-mini text-ink-2">{linkPath(option) || "/"}</span>
                </button>
              </li>
            ))}
          </ul>
        </PopoverContent>
      </Popover>
      <Button size="icon" variant="ghost" aria-label={t("common.remove")} onClick={onRemove}>
        <Trash2 className="ic h-3.5 w-3.5" aria-hidden="true" />
      </Button>
    </div>
  );
}

