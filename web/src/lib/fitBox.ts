/** The largest box of the aspect ratio that fits inside width x height; empty while either is unknown. */
export function fitBox(
  width: number,
  height: number,
  aspect: number,
): { width: number; height: number } {
  if (width <= 0 || height <= 0 || !(aspect > 0)) return { width: 0, height: 0 };
  if (width / height > aspect) return { width: height * aspect, height };
  return { width, height: width / aspect };
}
