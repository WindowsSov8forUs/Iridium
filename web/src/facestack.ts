// Pure geometry for 1–4 stacked channel avatars, shared by FaceStack and the standalone Hub window
// with zero main-app store/query imports.
export type StackSlot = { left: number; top: number; size: number };

// Normalized [left, top, diameter] fractions for 2–4 faces:
// 2: diagonal pair; 3 & 4: tilted organic cluster with a slightly larger front-bottom-right face.
const STACK_SPECS: Record<2 | 3 | 4, readonly [number, number, number][]> = {
  2: [
    [0, 0, 0.66],
    [0.34, 0.34, 0.66],
  ],
  3: [
    [0.28, 0, 0.53],
    [0, 0.33, 0.5],
    [0.42, 0.42, 0.58],
  ],
  4: [
    [0.11, 0, 0.5],
    [0.55, 0.11, 0.44],
    [0, 0.39, 0.47],
    [0.44, 0.44, 0.56],
  ],
};

/** Geometry for 1–4 stacked faces in a square `size` box. */
export function stackSlots(count: number, size: number): StackSlot[] {
  if (count <= 1) return [{ left: 0, top: 0, size }];
  const spec = STACK_SPECS[count === 2 ? 2 : count === 3 ? 3 : 4];
  return spec.map(([lx, ly, dr]) => {
    const d = Math.round(size * dr);
    const max = size - d;
    return {
      left: lx + dr >= 0.99 ? max : Math.min(max, Math.round(size * lx)),
      top: ly + dr >= 0.99 ? max : Math.min(max, Math.round(size * ly)),
      size: d,
    };
  });
}

/** Ring + subtle inset edge around each disc in a stacked face; tighter at small sizes (<=20px). */
export const stackShadow = (size: number) =>
  `inset 0 0 0 0.5px var(--disc-edge), 0 0 0 ${size <= 20 ? 1 : 1.5}px var(--row-bg, var(--paper))`;
