import { useLayoutEffect, useState } from 'react';

function readCode() {
  return new URLSearchParams(window.location.hash.slice(1)).get('code') ?? '';
}

export default function useMailCode(enabled = true) {
  const [code, setCode] = useState(() => enabled ? readCode() : '');

  useLayoutEffect(() => {
    if (!enabled) {
      setCode('');
      return;
    }
    function captureCode() {
      const incoming = readCode();
      if (!incoming) return;
      const { pathname, search } = window.location;
      window.history.replaceState(window.history.state, '', pathname + search);
      setCode(incoming);
    }

    captureCode();
    window.addEventListener('hashchange', captureCode);
    return () => window.removeEventListener('hashchange', captureCode);
  }, [enabled]);

  return code;
}
