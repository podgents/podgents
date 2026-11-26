/**
 * Message catalog (zh-CN / en).
 *
 * Error keys match `message_key` in `contracts/errors/v1/codes.json`:
 * the UI looks up text by message_key, error codes are never translated, and missing keys fall back to English.
 * Presence labels use `label_key` from `contracts/animation/v1/presence-map.json`.
 *
 * Both languages must be complete: `en` is typed `Record<MessageKey, string>`,
 * so a missing key fails the type check instead of relying on review.
 *
 * Domain catalogs live under `./messages/catalog`.
 */
export * from "./messages/index";
