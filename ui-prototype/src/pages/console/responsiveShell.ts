// Adaptive responsive shell helpers for narrow-screen editor, fullscreen inspector,
// fullscreen AI drawer, and virtual keyboard viewport tracking (Z07, Z08, Z09, Z10, Z12).

export type NarrowEditorStep = 'canvas' | 'tools' | 'properties';

export function resolveNarrowEditorPanels(
  step: NarrowEditorStep,
  hasSelectedNode: boolean,
): { showTools: boolean; showProperties: boolean; effectiveStep: NarrowEditorStep } {
  if (step === 'properties' && !hasSelectedNode) {
    return { showTools: false, showProperties: false, effectiveStep: 'canvas' };
  }
  return {
    showTools: step === 'tools',
    showProperties: step === 'properties' && hasSelectedNode,
    effectiveStep: step,
  };
}

// Z10: Compute soft-keyboard inset from VisualViewport dimensions.
export function computeKeyboardInset(
  layoutHeight: number,
  viewportHeight: number,
  offsetTop = 0,
): number {
  if (!Number.isFinite(layoutHeight) || !Number.isFinite(viewportHeight) || layoutHeight <= 0) {
    return 0;
  }
  const diff = Math.round(layoutHeight - viewportHeight - Math.max(0, offsetTop));
  // Ignore minor browser URL bar jitter (< 80px).
  return diff >= 80 ? diff : 0;
}

// Z09: Determine AI drawer width/mode based on viewport width.
export function resolveAIDrawerLayout(viewportWidth: number): {
  fullscreen: boolean;
  width: string | number;
} {
  if (viewportWidth <= 767) {
    return { fullscreen: true, width: '100vw' };
  }
  if (viewportWidth <= 1199) {
    return { fullscreen: false, width: Math.min(520, Math.round(viewportWidth * 0.62)) };
  }
  return { fullscreen: false, width: 540 };
}

// Z12: Tablet landscape two-column layout breakpoint helper.
export function classifyViewportBand(width: number): 'narrow' | 'tablet' | 'desktop' {
  if (width <= 767) return 'narrow';
  if (width <= 1199) return 'tablet';
  return 'desktop';
}
