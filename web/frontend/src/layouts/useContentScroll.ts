import { useLayoutEffect, useRef, type UIEvent } from 'react';
import { useLocation, useNavigationType } from 'react-router';

export default function useContentScroll() {
  const { key, hash } = useLocation();
  const navigation = useNavigationType();
  const main = useRef<HTMLElement>(null);
  const positions = useRef(new Map<string, number>());
  const previousKey = useRef(key);
  const restoring = useRef(false);

  useLayoutEffect(() => {
    const viewport = main.current;
    if (!viewport) return;
    const moved = previousKey.current !== key;
    previousKey.current = key;
    const saved = navigation === 'POP' ? positions.current.get(key) : undefined;
    let anchor = '';
    try {
      anchor = decodeURIComponent(hash.slice(1));
    } catch {
      // A malformed fragment has no target.
    }

    let frame = 0;
    function focus(target: HTMLElement) {
      if (moved) frame = requestAnimationFrame(() => target.focus({ preventScroll: true }));
    }

    function restore() {
      if (saved !== undefined) {
        viewport!.scrollTop = saved;
        return viewport!.scrollTop >= saved - 1;
      }
      if (anchor) {
        const heading = document.getElementById(anchor);
        if (!heading || !viewport!.contains(heading)) return false;
        heading.scrollIntoView({ block: 'start' });
        focus(heading);
        return true;
      }

      const title = viewport!.querySelector('h1');
      if (title) focus(title);
      return Boolean(title);
    }

    viewport.scrollTop = 0;
    if (!moved && !anchor && saved === undefined) return;
    if (restore()) return () => cancelAnimationFrame(frame);

    restoring.current = true;
    const observer = new MutationObserver(() => {
      if (restore()) stopWaiting();
    });
    observer.observe(viewport, { childList: true, subtree: true });

    function stopWaiting() {
      observer.disconnect();
      restoring.current = false;
    }
    const interruptions = new AbortController();
    for (const event of ['wheel', 'pointerdown', 'keydown']) {
      viewport.addEventListener(event, stopWaiting, { once: true, passive: true, signal: interruptions.signal });
    }
    return () => {
      stopWaiting();
      interruptions.abort();
      cancelAnimationFrame(frame);
    };
  }, [hash, key, navigation]);

  function onScroll(event: UIEvent<HTMLElement>) {
    if (!restoring.current) positions.current.set(key, event.currentTarget.scrollTop);
  }

  return { main, onScroll };
}
