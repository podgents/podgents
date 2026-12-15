import { createContext, useCallback, useContext, useMemo, useState, type ReactNode } from "react";

import { DesktopDownloadModal } from "@/components/shell/DesktopDownloadModal";

interface DesktopDownloadContextValue {
  openDownload: () => void;
  closeDownload: () => void;
  isOpen: boolean;
}

const DesktopDownloadContext = createContext<DesktopDownloadContextValue | null>(null);

/**
 * Provides a single shared DesktopDownloadModal across the website, auth pages, and workspace shell.
 */
export function DesktopDownloadProvider({
  baseUrl,
  downloadUrl,
  children,
}: {
  baseUrl?: string;
  downloadUrl?: string | null;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(false);

  const openDownload = useCallback(() => setOpen(true), []);
  const closeDownload = useCallback(() => setOpen(false), []);

  const value = useMemo(
    () => ({ openDownload, closeDownload, isOpen: open }),
    [openDownload, closeDownload, open],
  );

  return (
    <DesktopDownloadContext.Provider value={value}>
      {children}
      <DesktopDownloadModal
        open={open}
        onClose={closeDownload}
        baseUrl={baseUrl}
        downloadUrl={downloadUrl}
      />
    </DesktopDownloadContext.Provider>
  );
}

export function useOptionalDesktopDownload(): DesktopDownloadContextValue | null {
  return useContext(DesktopDownloadContext);
}

/**
 * Returns a trigger that opens the shared DesktopDownloadModal when inside DesktopDownloadProvider,
 * or mounts a local fallback modal when a page is rendered standalone.
 */
export function useDesktopDownloadTrigger(options?: {
  baseUrl?: string;
  downloadUrl?: string | null;
}): { openDownload: () => void; fallbackModal: ReactNode } {
  const shared = useOptionalDesktopDownload();
  const [localOpen, setLocalOpen] = useState(false);

  const openDownload = useCallback(() => {
    if (shared) {
      shared.openDownload();
    } else {
      setLocalOpen(true);
    }
  }, [shared]);

  const fallbackModal =
    !shared && localOpen ? (
      <DesktopDownloadModal
        open={localOpen}
        onClose={() => setLocalOpen(false)}
        baseUrl={options?.baseUrl}
        downloadUrl={options?.downloadUrl}
      />
    ) : null;

  return { openDownload, fallbackModal };
}
