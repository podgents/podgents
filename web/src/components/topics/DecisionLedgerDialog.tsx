import { useMemo } from "react";
import { Plus, X } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import type { TopicDecisionsState } from "@/hooks/useTopicDecisions";
import type { TopicDecision } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import type { Directory } from "./directory";
import { DecisionRow } from "./TopicDecisions";

/**
 * Full decision ledger dialog, grouped by decision status.
 *
 * Mirrors ResourceDialog: offers only the status categories that exist alongside All,
 * lets users record new entries, edit existing ones, or jump straight to source messages.
 */
export function DecisionLedgerDialog({
  open,
  onClose,
  state,
  directory,
  onCreate,
  onEdit,
  onJumpToSource,
}: {
  open: boolean;
  onClose: () => void;
  state?: TopicDecisionsState;
  directory: Directory;
  onCreate: () => void;
  onEdit: (decision: TopicDecision) => void;
  onJumpToSource: (decision: TopicDecision) => void;
}) {
  const { t } = useI18n();
  const items = useMemo(() => state?.items ?? [], [state?.items]);
  const active = useMemo(() => items.filter((item) => item.status === "active"), [items]);
  const superseded = useMemo(() => items.filter((item) => item.status === "superseded"), [items]);
  const reverted = useMemo(() => items.filter((item) => item.status === "reverted"), [items]);

  const categories: Array<{ value: string; label: string; items: TopicDecision[] }> = [
    { value: "all", label: t("detail.resources.all"), items },
  ];
  if (active.length > 0 && active.length !== items.length) {
    categories.push({ value: "active", label: t("decision.status.active"), items: active });
  }
  if (superseded.length > 0) {
    categories.push({ value: "superseded", label: t("decision.status.superseded"), items: superseded });
  }
  if (reverted.length > 0) {
    categories.push({ value: "reverted", label: t("decision.status.reverted"), items: reverted });
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
    >
      <DialogContent
        showClose={false}
        aria-describedby={undefined}
        className="flex max-h-[min(80dvh,660px)] w-[min(94vw,600px)] flex-col gap-0 overflow-hidden p-0"
      >
        <DialogHeader className="flex flex-none flex-row items-center gap-2 px-5 pb-2 pt-4">
          <DialogTitle className="flex-1">{t("detail.decisions")}</DialogTitle>
          <Button size="sm" variant="secondary" onClick={onCreate}>
            <Plus className="ic" aria-hidden="true" />
            {t("decision.add")}
          </Button>
          <DialogClose asChild>
            <button
              type="button"
              aria-label={t("common.close")}
              className="inline-grid size-7 flex-none place-items-center rounded-md border-0 bg-transparent text-ink-4 transition-colors hover:bg-surface-3 hover:text-ink"
            >
              <X className="size-4" aria-hidden="true" />
            </button>
          </DialogClose>
        </DialogHeader>

        {items.length === 0 ? (
          <div className="px-5 pb-7 pt-4 text-small text-ink-3">{t("detail.decisionsEmpty")}</div>
        ) : (
          <Tabs defaultValue="all" className="flex min-h-0 flex-1 flex-col">
            {categories.length > 1 ? (
              <TabsList className="mx-5 flex-none">
                {categories.map((category) => (
                  <TabsTrigger key={category.value} value={category.value} className="items-baseline">
                    {category.label}
                    <span className="text-tiny font-normal tabular-nums text-ink-4">{category.items.length}</span>
                  </TabsTrigger>
                ))}
              </TabsList>
            ) : null}
            {categories.map((category) => (
              <TabsContent
                key={category.value}
                value={category.value}
                className="m-0 min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 py-3"
              >
                <div className="flex flex-col gap-2">
                  {category.items.map((decision) => (
                    <DecisionRow
                      key={decision.id}
                      decision={decision}
                      directory={directory}
                      onEdit={onEdit}
                      onJumpToSource={(item) => {
                        onClose();
                        onJumpToSource(item);
                      }}
                    />
                  ))}
                </div>
              </TabsContent>
            ))}
          </Tabs>
        )}
      </DialogContent>
    </Dialog>
  );
}
