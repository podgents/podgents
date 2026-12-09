import { describe, expect, it } from "vitest";

import {
  clampBoundsToWorkArea,
  clampEmbeddedBounds,
  computeCollapsedBounds,
  computeExpandedBounds,
  computeMiniBounds,
  snapMiniBoundsToEdges,
  STAGE_COLLAPSED_SIZE,
  STAGE_EXPANDED_MIN,
  STAGE_EXPANDED_SIZE,
  STAGE_MINI_SIZE,
} from "../src/stage-layout";

describe("stage-window geometry", () => {
  const workArea = { x: 0, y: 24, width: 1440, height: 876 };

  it("places mini mode in the bottom-right corner and clamps off-screen saved positions", () => {
    expect(computeMiniBounds(workArea)).toEqual({
      x: 1440 - STAGE_MINI_SIZE.width - 18,
      y: 24 + 876 - STAGE_MINI_SIZE.height - 18,
      width: STAGE_MINI_SIZE.width,
      height: STAGE_MINI_SIZE.height,
    });

    const clamped = computeMiniBounds(workArea, { miniX: 5000, miniY: -200 });
    expect(clamped.x).toBe(1440 - STAGE_MINI_SIZE.width);
    expect(clamped.y).toBe(24);
  });

  it("magnetically snaps mini bounds to nearby display edges", () => {
    const nearRight = snapMiniBoundsToEdges(
      {
        x: 1440 - STAGE_MINI_SIZE.width - 6,
        y: 36,
        width: STAGE_MINI_SIZE.width,
        height: STAGE_MINI_SIZE.height,
      },
      workArea,
    );
    expect(nearRight.x).toBe(1440 - STAGE_MINI_SIZE.width - 18);
    expect(nearRight.y).toBe(24 + 18);

    const midScreen = snapMiniBoundsToEdges(
      { x: 520, y: 310, width: STAGE_MINI_SIZE.width, height: STAGE_MINI_SIZE.height },
      workArea,
    );
    expect(midScreen.x).toBe(520);
    expect(midScreen.y).toBe(310);
  });

  it("clamps embedded view bounds safely inside the main window content area", () => {
    expect(clampEmbeddedBounds({ x: 880, y: 56, width: 420, height: 700 }, { width: 1200, height: 720 })).toEqual({
      x: 880,
      y: 56,
      width: 320,
      height: 664,
    });
    expect(clampEmbeddedBounds({ x: -20, y: -10, width: 300, height: 200 }, { width: 1000, height: 600 })).toEqual({
      x: 0,
      y: 0,
      width: 300,
      height: 200,
    });
  });

  it("anchors the collapsed pill cleanly inside the work area", () => {
    const mini = computeMiniBounds(workArea);
    const pill = computeCollapsedBounds(workArea, mini);
    expect(pill).toEqual({
      x: mini.x + mini.width - STAGE_COLLAPSED_SIZE.width,
      y: mini.y + mini.height - STAGE_COLLAPSED_SIZE.height,
      width: STAGE_COLLAPSED_SIZE.width,
      height: STAGE_COLLAPSED_SIZE.height,
    });
  });

  it("centers expanded mode and respects small display bounds", () => {
    const expanded = computeExpandedBounds(workArea);
    expect(expanded.width).toBe(STAGE_EXPANDED_SIZE.width);
    expect(expanded.height).toBe(STAGE_EXPANDED_SIZE.height);
    expect(expanded.x).toBe(Math.round((1440 - STAGE_EXPANDED_SIZE.width) / 2));

    const smallScreen = { x: 0, y: 0, width: 800, height: 600 };
    const compact = computeExpandedBounds(smallScreen, { expandedWidth: 1200, expandedHeight: 900 });
    expect(compact.width).toBeLessThanOrEqual(Math.round(800 * 0.92));
    expect(compact.height).toBeLessThanOrEqual(Math.round(600 * 0.9));
    expect(compact.width).toBeGreaterThanOrEqual(STAGE_EXPANDED_MIN.width);
  });

  it("clamps arbitrary bounds safely inside negative multi-monitor coordinates", () => {
    const leftMonitor = { x: -1920, y: 0, width: 1920, height: 1080 };
    const result = clampBoundsToWorkArea({ x: -2400, y: 1200, width: 344, height: 222 }, leftMonitor);
    expect(result.x).toBe(-1920);
    expect(result.y).toBe(1080 - 222);
  });
});
