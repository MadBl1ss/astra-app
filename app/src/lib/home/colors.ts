export type Rgb = [number, number, number];

// The production CSS minifier can shorten a token like #ffffff to #fff.
export function hex(value: string, fallback: Rgb): Rgb {
  const color = value.trim().replace(/^#([0-9a-f])([0-9a-f])([0-9a-f])$/i, '#$1$1$2$2$3$3');
  if (!/^#[0-9a-f]{6}$/i.test(color)) return fallback;
  const rgb = parseInt(color.slice(1), 16);
  return [rgb >> 16, (rgb >> 8) & 255, rgb & 255];
}
