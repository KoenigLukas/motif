/** Edge of the canvas a cover is drawn to: enough for its colours, small enough to read at once. */
const SIZE = 32;

/**
 * The pixels of a cover, drawn small. The plain `<img>` request is the one CoverImage makes (no
 * `crossorigin`), so both share one download; the image is same-origin, so the canvas stays readable.
 * `decode()` keeps the decoding of a large cover off the main thread.
 */
export async function readCoverPixels(url: string): Promise<Uint8ClampedArray> {
  const image = new Image();
  image.decoding = 'async';
  image.src = url;
  await image.decode();
  const canvas = document.createElement('canvas');
  canvas.width = SIZE;
  canvas.height = SIZE;
  const context = canvas.getContext('2d', { willReadFrequently: true });
  if (!context) throw new Error('No canvas to read the cover with.');
  context.imageSmoothingQuality = 'medium';
  context.drawImage(image, 0, 0, SIZE, SIZE);
  return context.getImageData(0, 0, SIZE, SIZE).data;
}
