import type { ReactNode } from "react";
import { Download } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import type { MessageAttachment } from "@/lib/conversation";
import { formatBytes } from "@/lib/conversationFormat";
import { useI18n } from "@/lib/i18n";
import { describeFile } from "./AttachmentPreview";

export interface PreviewModalProps {
  attachment: MessageAttachment;
  onClose: () => void;
  onDownload: (attachment: MessageAttachment) => void;
  /** Optional view switch shown in the header. */
  headerAction?: ReactNode;
  children: ReactNode;
}

/**
 * Shared frame for attachment previews: file name and metadata in the header,
 * the viewer in the body, and close/download actions in the footer.
 */
export function PreviewModal({ attachment, onClose, onDownload, headerAction, children }: PreviewModalProps) {
  const { t } = useI18n();
  const missing = attachment.status === "missing";
  const meta = [
    describeFile(attachment.content_type, attachment.name),
    attachment.size_bytes ? formatBytes(attachment.size_bytes) : "",
  ]
    .filter(Boolean)
    .join(" · ");

  return (
    <Modal
      open
      onClose={onClose}
      parent={t("nav.topics")}
      title={attachment.name}
      description={meta || undefined}
      headerAction={headerAction}
      size="wide"
      className="max-w-[880px]"
      footer={
        <>
          <Button onClick={onClose}>{t("common.close")}</Button>
          <Button variant="primary" disabled={missing} onClick={() => onDownload(attachment)}>
            <Download className="ic" aria-hidden="true" />
            {t("chat.attachmentDownloadShort")}
          </Button>
        </>
      }
    >
      {children}
    </Modal>
  );
}
