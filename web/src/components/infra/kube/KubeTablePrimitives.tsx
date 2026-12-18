import { memo, type ReactNode } from "react";
import { FileCode2, Trash2 } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Tag } from "@/components/ui/pill";
import { TableCell } from "@/components/ui/table";
import { useI18n } from "@/lib/i18n";

/** Renders a resource name cell with an optional namespace subtitle. */
export const ResourceNameCell = memo(function ResourceNameCell({
  name,
  namespace,
  showNamespace,
  badge,
  meta,
}: {
  name: string;
  namespace?: string;
  showNamespace?: boolean;
  badge?: ReactNode;
  meta?: ReactNode;
}) {
  return (
    <TableCell>
      <div className="flex flex-col gap-0.5">
        {badge ? (
          <div className="flex items-center gap-1.5">
            <span className="font-mono text-small font-medium text-ink">{name}</span>
            {badge}
          </div>
        ) : (
          <span className="font-mono text-small font-medium text-ink">{name}</span>
        )}
        {meta ? (
          meta
        ) : showNamespace && namespace ? (
          <span className="font-mono text-micro text-ink-4">{namespace}</span>
        ) : null}
      </div>
    </TableCell>
  );
});

/** Renders standard row actions with optional leading controls, YAML inspection, and deletion. */
export const ResourceActionsCell = memo(function ResourceActionsCell({
  leading,
  onInspectYaml,
  canDelete,
  onDelete,
}: {
  leading?: ReactNode;
  onInspectYaml: () => void;
  canDelete?: boolean;
  onDelete?: () => void;
}) {
  const { t } = useI18n();

  return (
    <TableCell className="text-right" onClick={(e) => e.stopPropagation()}>
      <div className="inline-flex items-center justify-end gap-0.5">
        {leading}
        <Button
          size="icon-xs"
          variant="ghost"
          title="YAML"
          aria-label="YAML"
          onClick={onInspectYaml}
        >
          <FileCode2 className="h-3.5 w-3.5" aria-hidden="true" />
        </Button>
        {canDelete && onDelete ? (
          <Button
            size="icon-xs"
            variant="ghost"
            className="text-ink-3 hover:text-err"
            title={t("infra.k8s.action.delete")}
            aria-label={t("infra.k8s.action.delete")}
            onClick={onDelete}
          >
            <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        ) : null}
      </div>
    </TableCell>
  );
});

/** Renders a bounded inline list of mono tags with an overflow count. */
export const KeyTagList = memo(function KeyTagList({
  items,
  max,
}: {
  items: string[];
  max: number;
}) {
  return (
    <div className="flex flex-wrap items-center gap-1">
      {items.slice(0, max).map((entry) => (
        <Tag key={entry} className="font-mono text-micro">
          {entry}
        </Tag>
      ))}
      {items.length > max ? (
        <span className="font-mono text-micro text-ink-4">+{items.length - max}</span>
      ) : null}
    </div>
  );
});
