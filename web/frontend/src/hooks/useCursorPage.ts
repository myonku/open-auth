import { useState } from 'react';
import type { CursorPage } from '../api/management';
import { useResource } from './useResource';

export function useCursorPage<T>(path: string | null) {
  const [pages, setPages] = useState({ path, cursors: [''] });
  const current = pages.path === path ? pages : { path, cursors: [''] };
  if (current !== pages) setPages(current);
  const { cursors } = current;
  const cursor = cursors.at(-1) ?? '';
  const query = useResource<CursorPage<T>>(path ? path + (path.includes('?') ? '&' : '?') + 'cursor=' + encodeURIComponent(cursor) : null);
  const next = query.data?.next_cursor;
  return {
    ...query,
    first: cursors.length > 1 ? () => setPages({ path, cursors: [''] }) : undefined,
    previous: cursors.length > 1 ? () => setPages({ path, cursors: cursors.slice(0, -1) }) : undefined,
    next: next ? () => setPages({ path, cursors: [...cursors, next] }) : undefined,
  };
}
