/** Encode markup characters while preserving the browser-generated blob URL. */
export function encodeObjectUrl(url: string): string {
  return url
    .replace(/</g, "%3C")
    .replace(/>/g, "%3E")
    .replace(/"/g, "%22")
    .replace(/'/g, "%27");
}
