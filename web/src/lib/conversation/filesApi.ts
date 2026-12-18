import {
  baseUrl,
  encodeSegment,
  idempotencyKey,
  parseResponseFailure,
  requireWorkspace,
  triggerBlobDownload,
  workspacePath,
  type ClientConfig,
} from "../api";
import { loadFileBlob } from "../fileCache";

/** Authenticated attachment upload, cached blob retrieval, and browser file download helpers. */

interface UploadedFile {
  id: string;
  workspace_id?: string;
  name: string;
  content_type?: string;
  size_bytes?: number;
  checksum?: string;
  created_at?: string;
}

/** Uploads an attachment; identical content deduplicates server-side so retries stay safe. */
export async function uploadFile(config: ClientConfig, file: File, key?: string): Promise<UploadedFile> {
  const workspaceId = requireWorkspace(config);
  const form = new FormData();
  form.append("file", file, file.name);
  const response = await fetch(`${baseUrl(config)}${workspacePath(workspaceId, "/files")}`, {
    method: "POST",
    headers: {
      Accept: "application/json",
      ...(config.token ? { Authorization: `Bearer ${config.token}` } : {}),
      "Idempotency-Key": key ?? idempotencyKey(),
    },
    body: form,
  });
  if (!response.ok) {
    const failure = await parseResponseFailure(response);
    if (failure) throw failure;
    throw new Error(`upload_failed_${response.status}`);
  }
  return (await response.json()) as UploadedFile;
}

/** Fetches attachment bytes through the local cache using the Bearer token. */
export async function fetchFileBlob(config: ClientConfig, fileId: string, signal?: AbortSignal): Promise<Blob> {
  const workspaceId = requireWorkspace(config);
  return loadFileBlob(config, fileId, async () => {
    const response = await fetch(
      `${baseUrl(config)}${workspacePath(workspaceId, `/files/${encodeSegment(fileId)}/content`)}`,
      {
        headers: config.token ? { Authorization: `Bearer ${config.token}` } : {},
        signal,
      },
    );
    if (!response.ok) {
      const failure = await parseResponseFailure(response);
      if (failure) throw failure;
      throw new Error(`download_failed_${response.status}`);
    }
    return response.blob();
  });
}

/** Downloads an attachment blob and triggers saving under the original file name. */
export async function downloadFile(config: ClientConfig, fileId: string, name: string): Promise<void> {
  const blob = await fetchFileBlob(config, fileId);
  triggerBlobDownload(blob, name);
}
