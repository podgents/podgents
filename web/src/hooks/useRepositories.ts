import type { ClientConfig } from "@/lib/api";
import { listRepositories } from "@/lib/repositories";
import { useWsResource } from "./useAsyncResource";

export const useRepositories = (c: ClientConfig) =>
  useWsResource(c, "repositories", (ws, s) => listRepositories(c, ws, s));
