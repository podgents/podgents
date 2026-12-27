import { useMemo } from "react";

import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import type { ClientConfig } from "@/lib/api";
import type { MessageAttachment, TopicResource } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import type { TopicResourcesState } from "@/hooks/useTopicResources";
import { ResourceRow, usableResources } from "./TopicResources";
import { resourceGallery, resourceKey } from "./resourceDisplay";

/**
 * Everything the topic produced, grouped by kind.
 *
 * Files and links live in one resource list on the panel; the dialog is where the whole set
 * is browsed, so it keeps a category per kind and only offers the categories that exist.
 */
export function ResourceDialog({
  open,
  onClose,
  state,
  config,
  onPreview,
  onDownload,
}: {
  open: boolean;
  onClose: () => void;
  state?: TopicResourcesState;
  config?: ClientConfig;
  onPreview: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  onDownload: (attachment: MessageAttachment) => void;
}) {
  const { t } = useI18n();
  const items = useMemo(() => usableResources(state?.items), [state?.items]);
  const gallery = useMemo(() => resourceGallery(items), [items]);
  const files = items.filter((item) => item.kind === "file");
  const links = items.filter((item) => item.kind === "link");

  const categories: Array<{ value: string; label: string; items: TopicResource[] }> = [
    { value: "all", label: t("detail.resources.all"), items },
  ];
  if (files.length > 0) categories.push({ value: "file", label: t("detail.resources.files"), items: files });
  if (links.length > 0) categories.push({ value: "link", label: t("detail.resources.links"), items: links });

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
    >
      <DialogContent
        aria-describedby={undefined}
        className="flex max-h-[min(78dvh,640px)] w-[min(94vw,560px)] flex-col gap-0 overflow-hidden p-0"
      >
        <DialogHeader className="flex-none px-5 pb-1 pt-5">
          <DialogTitle>{t("detail.resources")}</DialogTitle>
        </DialogHeader>
        <Tabs defaultValue="all" className="flex min-h-0 flex-1 flex-col">
          <TabsList className="mx-5 flex-none">
            {categories.map((category) => (
              <TabsTrigger key={category.value} value={category.value} className="items-baseline">
                {category.label}
                <span className="text-tiny font-normal tabular-nums text-ink-4">{category.items.length}</span>
              </TabsTrigger>
            ))}
          </TabsList>
          {categories.map((category) => (
            <TabsContent
              key={category.value}
              value={category.value}
              className="m-0 min-h-0 flex-1 overflow-y-auto overscroll-contain px-2 py-2"
            >
              <div className="flex flex-col gap-1">
                {category.items.map((resource) => (
                  <ResourceRow
                    key={resourceKey(resource)}
                    resource={resource}
                    gallery={gallery}
                    config={config}
                    onPreview={onPreview}
                    onDownload={onDownload}
                  />
                ))}
              </div>
            </TabsContent>
          ))}
        </Tabs>
      </DialogContent>
    </Dialog>
  );
}
