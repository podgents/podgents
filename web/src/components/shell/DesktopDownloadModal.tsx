import { lazy, Suspense } from "react";
import type { DesktopDownloadModalProps } from "./DesktopDownloadModalBody";

export type { DesktopDownloadModalProps };

const LazyDesktopDownloadModalBody = lazy(() =>
  import("./DesktopDownloadModalBody").then((module) => ({ default: module.DesktopDownloadModal })),
);

/** Lazy wrapper that keeps release-fetching and download UI out of the initial bundle until opened. */
export function DesktopDownloadModal(props: DesktopDownloadModalProps) {
  if (!props.open) return null;
  return (
    <Suspense fallback={null}>
      <LazyDesktopDownloadModalBody {...props} />
    </Suspense>
  );
}
