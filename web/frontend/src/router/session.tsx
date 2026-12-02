import { createContext, useContext, useEffect, useEffectEvent, useState } from 'react';
import { matchPath, Outlet, useLocation } from 'react-router';
import { ApiError, sessionExpiredEvent } from '../api/client';
import { type Me } from '../api/management';
import { useResource } from '../hooks/useResource';
import useMailCode from '../hooks/useMailCode';

interface Session {
  me: Me;
  actingOrgId?: string;
  emailCode: string;
  reload: () => void;
}

type SessionState =
  | { status: 'checking' }
  | { status: 'anonymous' }
  | { status: 'unavailable'; error: unknown; retry: () => void }
  | { status: 'authenticated'; session: Session };

const SessionContext = createContext<SessionState>({ status: 'checking' });
const selectionKey = 'open-auth.acting-organization';

function readSelection() {
  try { return sessionStorage.getItem(selectionKey) ?? ''; }
  catch { return ''; }
}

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
  const [selection, setSelection] = useState(readSelection);
  const fromPath = matchPath('/orgs/:actingOrgId/*', pathname)?.params.actingOrgId?.toLowerCase();
  const prefix = me?.navigation_scope ? me.navigation_scope + '/' : undefined;
  const remembered = prefix && selection.startsWith(prefix) ? selection.slice(prefix.length) : undefined;
  const hasDuty = (id?: string) => me?.duties.some((duty) => duty.organization_id === id);
  const actingOrgId = hasDuty(fromPath) ? fromPath : hasDuty(remembered) ? remembered : undefined;
  const anonymous = expired || (current.error instanceof ApiError && current.error.status === 401);

  useEffect(() => {
    if (!prefix && !anonymous) return;
    const next = !anonymous && prefix && actingOrgId ? prefix + actingOrgId : '';
    setSelection(next);
    try {
      if (next) sessionStorage.setItem(selectionKey, next);
      else sessionStorage.removeItem(selectionKey);
    } catch {
      // The current tab can still keep the selection in memory.
    }
  }, [actingOrgId, anonymous, prefix]);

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
        actingOrgId,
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
