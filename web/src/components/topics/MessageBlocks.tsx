import { lazy, Suspense, useMemo } from "react";

import type { ClientConfig } from "@/lib/api";
import type { Message } from "@/lib/conversation";
import { splitBodyWithBlocks, type MessageBlock, type MessageInteraction } from "@/lib/richBlocks";
import type { MarkdownAttachmentContext } from "./InlineAttachment";
import { Markdown } from "./Markdown";
import { ActionsBlockBar, ConfirmBlockCard } from "./blocks/ConfirmAndActionsBlocks";
import { ChartBlockCard, MetricsBlockCard } from "./blocks/DataVizBlocks";
import {
  CalloutBlockCard,
  ChecklistBlockCard,
  CollapsibleBlockCard,
  DiffBlockCard,
  KeyValueBlockCard,
  TabsBlockCard,
  TimelineBlockCard,
} from "./blocks/EngineeringBlocks";
import { InteractiveFormBlock } from "./blocks/InteractiveFormBlock";

const EntityCardBlockView = lazy(() =>
  import("./blocks/EntityCardBlock").then((mod) => ({ default: mod.EntityCardBlockView })),
);
const CardGridBlockView = lazy(() =>
  import("./blocks/EntityCardBlock").then((mod) => ({ default: mod.CardGridBlockView })),
);
const MonitoringBlockCard = lazy(() =>
  import("./blocks/ConsoleAnalyticsBlocks").then((mod) => ({ default: mod.MonitoringBlockCard })),
);
const StatsBlockCard = lazy(() =>
  import("./blocks/ConsoleAnalyticsBlocks").then((mod) => ({ default: mod.StatsBlockCard })),
);

export interface MessageBlocksProps {
  message: Message;
  attachments?: MarkdownAttachmentContext;
  mentionNames?: string[];
  config?: ClientConfig;
  isTopicOwner?: boolean;
  compactLayout?: boolean;
  hideBody?: boolean;
  authorName?: string;
  onSubmitInteraction?: (messageId: string, blockId: string, payload: Record<string, unknown>) => Promise<void>;
  onQuickReply?: (text: string, replyToMessage: Message) => Promise<void> | void;
  onQuoteToDraft?: (snippet: { text: string; mentionName?: string }) => void;
}

/**
 * Renders a message body seamlessly interleaved with structured rich blocks.
 * Blocks referenced via `:::block <id>` appear inline; remaining blocks render below the prose.
 */
export function MessageBlocks({
  message,
  attachments,
  mentionNames,
  config,
  isTopicOwner = false,
  compactLayout = false,
  hideBody = false,
  authorName,
  onSubmitInteraction,
  onQuickReply,
  onQuoteToDraft,
}: MessageBlocksProps) {
  const segments = useMemo(
    () => splitBodyWithBlocks(hideBody ? "" : (message.body ?? ""), message.blocks ?? []),
    [hideBody, message.body, message.blocks],
  );

  const interactionsByBlock = useMemo(() => {
    const map = new Map<string, MessageInteraction>();
    for (const item of message.interactions ?? []) {
      map.set(item.block_id, item);
    }
    return map;
  }, [message.interactions]);

  if (segments.length === 0) return null;

  return (
    <div className="flex min-w-0 flex-col gap-2.5">
      {segments.map((seg, idx) => {
        if (seg.kind === "markdown") {
          return (
            <Markdown
              key={`md:${idx}`}
              source={seg.text}
              attachments={attachments}
              mentionNames={mentionNames}
            />
          );
        }
        return (
          <RichBlockRenderer
            key={seg.block.id || `blk:${idx}`}
            block={seg.block}
            interaction={interactionsByBlock.get(seg.block.id)}
            message={message}
            config={config}
            isTopicOwner={isTopicOwner}
            compactLayout={compactLayout}
            authorName={authorName}
            onSubmitInteraction={onSubmitInteraction}
            onQuickReply={onQuickReply}
            onQuoteToDraft={onQuoteToDraft}
          />
        );
      })}
    </div>
  );
}

function RichBlockRenderer({
  block,
  interaction,
  message,
  config,
  isTopicOwner,
  compactLayout,
  authorName,
  onSubmitInteraction,
  onQuickReply,
  onQuoteToDraft,
}: {
  block: MessageBlock;
  interaction?: MessageInteraction;
  message: Message;
  config?: ClientConfig;
  isTopicOwner: boolean;
  compactLayout: boolean;
  authorName?: string;
  onSubmitInteraction?: (messageId: string, blockId: string, payload: Record<string, unknown>) => Promise<void>;
  onQuickReply?: (text: string, replyToMessage: Message) => Promise<void> | void;
  onQuoteToDraft?: (snippet: { text: string; mentionName?: string }) => void;
}) {
  const submit = onSubmitInteraction
    ? (payload: Record<string, unknown>) => onSubmitInteraction(message.id, block.id, payload)
    : undefined;

  switch (block.type) {
    case "entity_card":
      return (
        <Suspense fallback={null}>
          <EntityCardBlockView block={block} config={config} compactLayout={compactLayout} />
        </Suspense>
      );
    case "card_grid":
      return (
        <Suspense fallback={null}>
          <CardGridBlockView block={block} config={config} compactLayout={compactLayout} />
        </Suspense>
      );
    case "monitoring":
      return (
        <Suspense fallback={null}>
          <MonitoringBlockCard block={block} compactLayout={compactLayout} />
        </Suspense>
      );
    case "stats":
      return (
        <Suspense fallback={null}>
          <StatsBlockCard block={block} config={config} compactLayout={compactLayout} />
        </Suspense>
      );
    case "form":
      return (
        <InteractiveFormBlock
          block={block}
          interaction={interaction}
          config={config}
          isOwner={isTopicOwner}
          compactLayout={compactLayout}
          onSubmit={submit}
        />
      );
    case "confirm":
      return (
        <ConfirmBlockCard
          block={block}
          interaction={interaction}
          isOwner={isTopicOwner}
          onSubmit={submit}
        />
      );
    case "actions":
      return (
        <ActionsBlockBar
          block={block}
          onQuickReply={onQuickReply ? (text) => onQuickReply(text, message) : undefined}
        />
      );
    case "metrics":
      return <MetricsBlockCard block={block} compactLayout={compactLayout} />;
    case "chart":
      return <ChartBlockCard block={block} />;
    case "callout":
      return <CalloutBlockCard block={block} />;
    case "key_value":
      return <KeyValueBlockCard block={block} compactLayout={compactLayout} />;
    case "checklist":
      return (
        <ChecklistBlockCard
          block={block}
          interaction={interaction}
          isOwner={isTopicOwner}
          onSubmit={submit}
        />
      );
    case "timeline":
      return <TimelineBlockCard block={block} />;
    case "diff":
      return <DiffBlockCard block={block} authorName={authorName} onQuoteToDraft={onQuoteToDraft} />;
    case "collapsible":
      return <CollapsibleBlockCard block={block} />;
    case "tabs":
      return <TabsBlockCard block={block} />;
    default:
      return null;
  }
}
