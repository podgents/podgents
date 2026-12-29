import { useState } from "react";
import { Check, ChevronDown } from "lucide-react";

import { Command, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from "@/components/ui/command";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { cn } from "@/lib/cn";
import type { ModelOption } from "@/lib/catalog";
import { useI18n } from "@/lib/i18n";

/** Empty-value option: clear the model and let the tool pick its own default. */
export const TOOL_DEFAULT = "__tool_default__";

/**
 * Model selection: a reported catalog can hold hundreds of models, so this is a searchable list
 * rather than a plain dropdown.
 *
 * Only models the tool reported are listed; a saved model that is no longer in the catalog stays
 * visible and selectable so it never looks silently reset to the default.
 */
export function ModelPicker({
  models,
  value,
  disabled,
  onChange,
  id,
  className,
  ariaLabel,
  allowDefault = true,
  allowStale = true,
  invalid = false,
  placeholder,
}: {
  models: ModelOption[];
  value: string;
  disabled?: boolean;
  onChange: (value: string) => void;
  id?: string;
  className?: string;
  ariaLabel?: string;
  /** When false, hides the empty "tool default" choice and requires selecting a reported model. */
  allowDefault?: boolean;
  /** When false, a saved model absent from the reported catalog is not offered as a selectable option. */
  allowStale?: boolean;
  invalid?: boolean;
  placeholder?: string;
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const selected = models.find((model) => model.id === value);
  const label = selected ? (selected.label ?? selected.id) : value;
  const stale = Boolean(value) && !selected;
  const emptyDisabled = !allowDefault && models.length === 0 && (!stale || !allowStale);
  const fallbackLabel = allowDefault ? t("agent.field.modelDefault") : (placeholder ?? t("agent.field.modelEmpty"));

  const select = (next: string) => {
    onChange(next === TOOL_DEFAULT ? "" : next);
    setOpen(false);
  };

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button
          id={id}
          type="button"
          role="combobox"
          aria-expanded={open}
          aria-label={ariaLabel}
          aria-invalid={invalid || undefined}
          disabled={disabled || emptyDisabled}
          className={cn(
            "flex h-9 w-full min-w-0 items-center justify-between gap-2 rounded-[10px] border bg-surface px-3",
            "text-left text-base text-ink outline-none transition-[border-color,box-shadow] duration-150",
            invalid
              ? "border-err focus-visible:border-err focus-visible:shadow-ring"
              : "border-line-2 focus-visible:border-brand-400 focus-visible:shadow-ring",
            "disabled:cursor-not-allowed disabled:opacity-60",
            !label && "text-ink-4",
            className,
          )}
        >
          <span className={cn("truncate", stale && "font-mono text-mini")}>{label || fallbackLabel}</span>
          <ChevronDown className="ic flex-none text-ink-3" aria-hidden="true" />
        </button>
      </PopoverTrigger>
      <PopoverContent
        align="start"
        sideOffset={6}
        className="w-[var(--radix-popover-trigger-width)] min-w-[min(260px,calc(100vw-24px))] max-w-[calc(100vw-24px)] p-0"
        onCloseAutoFocus={(event) => event.preventDefault()}
      >
        <Command loop>
          <CommandInput placeholder={t("agent.field.modelSearch")} aria-label={t("agent.field.modelSearch")} />
          <CommandList className="max-h-[280px] overflow-y-auto overscroll-contain p-1">
            <CommandEmpty>{t("agent.field.modelEmpty")}</CommandEmpty>
            <CommandGroup>
              {allowDefault ? (
                <CommandItem value={TOOL_DEFAULT} onSelect={() => select(TOOL_DEFAULT)} className="justify-between">
                  <span>{t("agent.field.modelDefault")}</span>
                  {!value ? <Check className="ic h-3.5 w-3.5 text-brand-500" aria-hidden="true" /> : null}
                </CommandItem>
              ) : null}
              {stale && allowStale ? (
                <CommandItem value={value} onSelect={() => select(value)} className="justify-between font-mono text-mini">
                  <span className="truncate">{value}</span>
                  <Check className="ic h-3.5 w-3.5 flex-none text-brand-500" aria-hidden="true" />
                </CommandItem>
              ) : null}
              {models.map((model) => (
                <CommandItem
                  key={model.id}
                  value={model.id}
                  keywords={[model.label ?? ""]}
                  onSelect={() => select(model.id)}
                  className="justify-between"
                >
                  <span className="truncate">{model.label ?? model.id}</span>
                  {model.id === value ? (
                    <Check className="ic h-3.5 w-3.5 flex-none text-brand-500" aria-hidden="true" />
                  ) : null}
                </CommandItem>
              ))}
            </CommandGroup>
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  );
}
