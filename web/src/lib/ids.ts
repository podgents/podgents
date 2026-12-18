export const shortId = (id: string | undefined | null): string =>
  !id ? "" : id.length <= 12 ? id : `${id.slice(0, 6)}…${id.slice(-4)}`;
