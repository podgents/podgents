import type { ClientConfig } from "./api";
import { fetchFileBlob } from "./conversation";
import { fileObjectUrl } from "./fileCache";

/**
 * File content is read with the session's credentials (`GET /workspaces/{id}/files/{id}/content`).
 *
 * Display images such as avatars appear repeatedly in lists, so the address comes from the local
 * file cache: each image is downloaded once and reused across mounts and reloads.
 * Returns null on download failure so callers can fall back to a default marker.
 */
export function fileContentUrl(config: ClientConfig, fileId: string): Promise<string | null> {
  return fileObjectUrl(config, fileId, () => fetchFileBlob(config, fileId));
}
