import { memo } from "react";
import {
  Anchor,
  Archive,
  ArchiveRestore,
  CornerDownRight,
  MoreHorizontal,
  Pencil,
  Pin,
  PinOff,
  RotateCcw,
} from "lucide-react";

import { Menu, MenuItem, MenuSeparator } from "@/components/ui/menu";
import { cn } from "@/lib/cn";
import type { Topic } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import type { TopicCardSize } from "@/lib/topicLayout";
import { CardSizeMatrix } from "./CardSizeMatrix";

export interface TopicCardMenuProps {
  topic: Topic;
  embedded: boolean;
  canManage: boolean;
  pinned: boolean;
  archived: boolean;
  positionPinned: boolean;
  hasCustomSize: boolean;
  canSpanWide: boolean;
  currentSize: TopicCardSize | null;
  onResizePreset?: (topicId: string, size: TopicCardSize) => void;
  onResetSize?: (topicId: string) => void;
  onUnpinPosition?: (topicId: string) => void;
  onTogglePinned: () => void;
  onStartRename: () => void;
  onOpenSubtopicDialog: (topic: Topic) => void;
  onToggleArchive: () => void;
}

/** Overflow menu for a TopicCard: size matrix, layout reset, pin, rename, subtopic, archive. */
export const TopicCardMenu = memo(function TopicCardMenu({
  topic,
  embedded,
  canManage,
  pinned,
  archived,
  positionPinned,
  hasCustomSize,
  canSpanWide,
  currentSize,
  onResizePreset,
  onResetSize,
  onUnpinPosition,
  onTogglePinned,
  onStartRename,
  onOpenSubtopicDialog,
  onToggleArchive,
}: TopicCardMenuProps) {
  const { t } = useI18n();

  return (
    <Menu
      align="end"
      trigger={({ open }) => (
        <button
          type="button"
          className={cn("tc-icon-btn", open && "is-active")}
          aria-label={t("topics.cards.size")}
          title={t("topics.cards.size")}
        >
          <MoreHorizontal className="h-3.5 w-3.5" aria-hidden="true" />
        </button>
      )}
    >
      {({ close }) => (
        <>
          {!embedded && onResizePreset && onResetSize && currentSize ? (
            <>
              <CardSizeMatrix
                current={currentSize}
                canSpanWide={canSpanWide}
                label={t("topics.cards.size")}
                formatSize={(cols, rows) => t("topics.cards.sizeGrid", { cols, rows })}
                onSelect={(size) => {
                  onResizePreset(topic.id, size);
                  close();
                }}
              />
              {hasCustomSize ? (
                <MenuItem
                  icon={<RotateCcw className="h-3.5 w-3.5" />}
                  onSelect={() => {
                    close();
                    onResetSize(topic.id);
                  }}
                >
                  {t("topics.cards.resetSizes")}
                </MenuItem>
              ) : null}
              {positionPinned && onUnpinPosition ? (
                <MenuItem
                  icon={<Anchor className="h-3.5 w-3.5" />}
                  onSelect={() => {
                    close();
                    onUnpinPosition(topic.id);
                  }}
                >
                  {t("topics.cards.unpinPosition")}
                </MenuItem>
              ) : null}
              <MenuSeparator />
            </>
          ) : null}
          {embedded && canManage ? (
            <MenuItem
              icon={pinned ? <PinOff className="h-3.5 w-3.5" /> : <Pin className="h-3.5 w-3.5" />}
              onSelect={() => {
                close();
                onTogglePinned();
              }}
            >
              {t(pinned ? "topics.unpin" : "topics.pin")}
            </MenuItem>
          ) : null}
          {canManage ? (
            <MenuItem
              icon={<Pencil className="h-3.5 w-3.5" />}
              onSelect={() => {
                close();
                onStartRename();
              }}
            >
              {t("topic.rename")}
            </MenuItem>
          ) : null}
          <MenuItem
            icon={<CornerDownRight className="h-3.5 w-3.5" />}
            onSelect={() => {
              close();
              onOpenSubtopicDialog(topic);
            }}
          >
            {t("subtopic.new")}
          </MenuItem>
          {canManage ? (
            <MenuItem
              icon={archived ? <ArchiveRestore className="h-3.5 w-3.5" /> : <Archive className="h-3.5 w-3.5" />}
              onSelect={() => {
                close();
                onToggleArchive();
              }}
            >
              {t(archived ? "topics.restore" : "topics.archive")}
            </MenuItem>
          ) : null}
        </>
      )}
    </Menu>
  );
});
