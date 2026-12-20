import { useEffect, useState } from 'react';
import { computeKeyboardInset, resolveAIDrawerLayout } from './responsiveShell';

// Z09 & Z10: Track viewport width and visualViewport soft-keyboard inset for fullscreen AI drawer & composer visibility.
export function useResponsiveAIDrawer() {
  const [viewportWidth, setViewportWidth] = useState(() =>
    typeof window !== 'undefined' ? window.innerWidth : 1280,
  );
  const [keyboardInset, setKeyboardInset] = useState(0);

  useEffect(() => {
    if (typeof window === 'undefined') return;
    const update = () => {
      setViewportWidth(window.innerWidth);
      const vv = window.visualViewport;
      if (vv) {
        setKeyboardInset(computeKeyboardInset(window.innerHeight, vv.height, vv.offsetTop));
      } else {
        setKeyboardInset(0);
      }
    };
    update();
    window.addEventListener('resize', update);
    window.visualViewport?.addEventListener('resize', update);
    window.visualViewport?.addEventListener('scroll', update);
    return () => {
      window.removeEventListener('resize', update);
      window.visualViewport?.removeEventListener('resize', update);
      window.visualViewport?.removeEventListener('scroll', update);
    };
  }, []);

  const layout = resolveAIDrawerLayout(viewportWidth);
  return { ...layout, keyboardInset };
}
