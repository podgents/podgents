import type { ClientConfig } from "./api";
import { fetchFileBlob } from "./conversation";
import { fileObjectUrl } from "./fileCache";

export const fileContentUrl = (config: ClientConfig, fileId: string): Promise<string | null> =>
  fileObjectUrl(config, fileId, () => fetchFileBlob(config, fileId));
