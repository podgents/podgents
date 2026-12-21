import { createContext, useCallback, useContext, useMemo, useState, type ReactNode } from "react";
import { DesktopDownloadModal } from "@/components/shell/DesktopDownloadModal";

interface DesktopDownloadContextValue { openDownload: () => void; closeDownload: () => void; isOpen: boolean; }
const Ctx = createContext<DesktopDownloadContextValue | null>(null);

/** Provides a single shared DesktopDownloadModal across the site, auth pages, and workspace shell. */
export function DesktopDownloadProvider({ baseUrl, downloadUrl, children }: { baseUrl?: string; downloadUrl?: string | null; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const openDownload = useCallback(() => setOpen(true), []);
  const closeDownload = useCallback(() => setOpen(false), []);
  const value = useMemo(() => ({ openDownload, closeDownload, isOpen: open }), [openDownload, closeDownload, open]);
  return (
    <Ctx.Provider value={value}>
      {children}
      <DesktopDownloadModal open={open} onClose={closeDownload} baseUrl={baseUrl} downloadUrl={downloadUrl} />
    </Ctx.Provider>
  );
}

export const useOptionalDesktopDownload = (): DesktopDownloadContextValue | null => useContext(Ctx);

export function useDesktopDownloadTrigger(options?: { baseUrl?: string; downloadUrl?: string | null }) {
  const shared = useOptionalDesktopDownload();
  const [localOpen, setLocalOpen] = useState(false);
  const openDownload = useCallback(() => { if (shared) shared.openDownload(); else setLocalOpen(true); }, [shared]);
  return { openDownload, fallbackModal: !shared && localOpen ? <DesktopDownloadModal open onClose={() => setLocalOpen(false)} baseUrl={options?.baseUrl} downloadUrl={options?.downloadUrl} /> : null };
}
