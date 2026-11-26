/**
 * Files from the clipboard.
 *
 * Screenshots, images copied from elsewhere, and files copied from the
 * filesystem all arrive from the clipboard as `File` objects; plain text has
 * no file entries, so an empty array is returned and the caller keeps the
 * browser's native paste behavior.
 * Do not guess types or rename here: the upload path is validated by the
 * server, and the client only hands over the bytes.
 */
export function clipboardFiles(data: DataTransfer | null | undefined): File[] {
  if (!data) return [];
  const files: File[] = [];
  if (data.files && data.files.length > 0) {
    for (const file of Array.from(data.files)) files.push(file);
  }
  if (files.length > 0) return files;
  if (!data.items) return files;
  for (const item of Array.from(data.items)) {
    if (item.kind !== "file") continue;
    const file = item.getAsFile();
    if (file) files.push(file);
  }
  return files;
}
