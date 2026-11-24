import { useEffect, useState } from 'react';
import { get } from '../api/client';

interface ResourceState<T> {
  path: string | null;
  data?: T;
  error?: unknown;
  loading: boolean;
}

export function useResource<T>(path: string | null, load: (path: string, signal: AbortSignal) => Promise<T> = get) {
  const [state, setState] = useState<ResourceState<T>>({ path, loading: Boolean(path) });
  const [revision, setRevision] = useState(0);

  useEffect(() => {
    if (!path) return;
    const controller = new AbortController();
    setState((current) => ({ path, loading: true, data: current.path === path ? current.data : undefined }));
    load(path, controller.signal).then(
      (data) => { if (!controller.signal.aborted) setState({ path, data, loading: false }); },
      (error: unknown) => { if (!controller.signal.aborted) setState({ path, error, loading: false }); },
    );
    return () => controller.abort();
  }, [path, revision, load]);

  return {
    ...(state.path === path ? state : { path, loading: Boolean(path), data: undefined, error: undefined }),
    reload: () => setRevision((value) => value + 1),
  };
}
