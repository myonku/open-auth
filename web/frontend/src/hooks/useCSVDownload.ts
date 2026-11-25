import { useEffect, useRef, useState } from 'react';
import { getCSV } from '../api/client';

export function useCSVDownload() {
  const active = useRef<AbortController | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  useEffect(() => () => active.current?.abort(), []);

  async function download(pathFor: (cursor: string) => string, filename: string) {
    if (active.current) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true);
    setError(undefined);
    try {
      const contents = ['\uFEFF'];
      let cursor = '';
      do {
        const page = await getCSV(pathFor(cursor), controller.signal);
        contents.push(page.data);
        cursor = page.cursor ?? '';
      } while (cursor);
      if (controller.signal.aborted) return;
      const url = URL.createObjectURL(new Blob(contents, { type: 'text/csv;charset=utf-8' }));
      const link = document.createElement('a');
      link.href = url;
      link.download = filename;
      link.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    } catch (failure) {
      if (!controller.signal.aborted) setError(failure);
    } finally {
      active.current = null;
      if (!controller.signal.aborted) setBusy(false);
    }
  }
  return { download, busy, error };
}
