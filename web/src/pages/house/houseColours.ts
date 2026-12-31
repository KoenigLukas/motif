/**
 * The colours of the house as the graphics card takes them. They are the names of the style sheet, read from hidden
 * elements that wear them, so light, dark and more contrast need nothing here.
 */
export type Colour = readonly [number, number, number];

let pixel: CanvasRenderingContext2D | null | undefined;

/** Any CSS colour as red, green, blue and alpha from 0 to 1; the browser does the conversion. */
export function parseColour(css: string): readonly [number, number, number, number] {
  if (pixel === undefined) {
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 1;
    pixel = canvas.getContext('2d', { willReadFrequently: true });
  }
  if (!pixel) return [0.5, 0.5, 0.5, 1];
  pixel.clearRect(0, 0, 1, 1);
  pixel.fillStyle = css;
  pixel.fillRect(0, 0, 1, 1);
  const [r, g, b, a] = pixel.getImageData(0, 0, 1, 1).data as unknown as [number, number, number, number];
  return [r / 255, g / 255, b / 255, a / 255];
}

/** The ground an element wears. */
export function groundOf(element: Element): Colour {
  const [r, g, b] = parseColour(getComputedStyle(element).backgroundColor);
  return [r, g, b];
}

/** How dark the shadow colour of an element is. */
export function depthOf(element: Element): number {
  return parseColour(getComputedStyle(element).backgroundColor)[3];
}

const HILLS_PX = 256;

/** The drawn hills of a place (PlaceHills) as a picture for its floor; null without a canvas. */
export function hillsPicture(svg: SVGSVGElement): HTMLCanvasElement | null {
  const canvas = document.createElement('canvas');
  canvas.width = canvas.height = HILLS_PX;
  const context = canvas.getContext('2d');
  if (!context || typeof Path2D === 'undefined') return null;
  context.scale(HILLS_PX / 100, HILLS_PX / 100);
  context.fillStyle = getComputedStyle(svg).backgroundColor;
  context.fillRect(0, 0, 100, 100);
  for (const path of svg.querySelectorAll('path')) {
    const { fill, opacity } = getComputedStyle(path);
    const [, down = '0', flat = '1'] = /translate\(0 ([\d.]+)\) scale\(1 ([\d.]+)\)/.exec(path.getAttribute('transform') ?? '') ?? [];
    context.save();
    context.translate(0, Number(down));
    context.scale(1, Number(flat));
    context.globalAlpha = Number(opacity) || 1;
    context.fillStyle = fill;
    context.fill(new Path2D(path.getAttribute('d') ?? ''));
    context.restore();
  }
  return canvas;
}
