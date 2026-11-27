import { createContext, useContext, useEffect, useEffectEvent, useState } from 'react';
import { Outlet, useLocation } from 'react-router';
import { ApiError, sessionExpiredEvent } from '../api/client';
import { type Me } from '../api/management';
import { useResource } from '../hooks/useResource';
import useMailCode from '../hooks/useMailCode';

interface Session {
  me: Me;
  emailCode: string;
  reload: () => void;
}

type SessionState =
  | { status: 'checking' }
  | { status: 'anonymous' }
  | { status: 'unavailable'; error: unknown; retry: () => void }
  | { status: 'authenticated'; session: Session };

const SessionContext = createContext<SessionState>({ status: 'checking' });

export function useSessionState() {
  return useContext(SessionContext);
}

export function useSession() {
  const state = useSessionState();
  if (state.status !== 'authenticated') throw new Error('An authenticated platform session is required.');
  return state.session;
}

export function PlatformSession() {
  const { pathname } = useLocation();
  const current = useResource<Me>('/management/me');
  const emailCode = useMailCode(pathname === '/credentials/email');
  const [expired, setExpired] = useState(false);
  const me = current.data;

  const recheckSession = useEffectEvent(() => {
    if (me) current.reload();
  });
  useEffect(() => {
    recheckSession();
  }, [pathname]);
  useEffect(() => {
    const recheck = () => recheckSession();
    const expire = () => setExpired(true);
    window.addEventListener('focus', recheck);
    window.addEventListener(sessionExpiredEvent, expire);
    return () => {
      window.removeEventListener('focus', recheck);
      window.removeEventListener(sessionExpiredEvent, expire);
    };
  }, []);

  let state: SessionState = { status: 'checking' };
  if (expired) {
    state = { status: 'anonymous' };
  } else if (me) {
    state = {
      status: 'authenticated',
      session: {
        me,
        emailCode,
        reload: current.reload,
      },
    };
  } else if (current.error instanceof ApiError && current.error.status === 401) {
    state = { status: 'anonymous' };
  } else if (current.error) {
    state = { status: 'unavailable', error: current.error, retry: current.reload };
  }

  return <SessionContext.Provider value={state}><Outlet /></SessionContext.Provider>;
}
