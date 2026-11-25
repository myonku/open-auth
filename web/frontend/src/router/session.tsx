import { createContext, useContext, useEffect, useEffectEvent, useState } from 'react';
import { Outlet, useLocation } from 'react-router';
import { ApiError } from '../api/client';
import { EMPTY_ID, type Me } from '../api/management';
import { useResource } from '../hooks/useResource';
import useMailCode from '../hooks/useMailCode';

interface Session {
  me: Me;
  organization: string;
  manager: boolean;
  emailCode: string;
  selectOrganization: (id: string) => void;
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
  const [selection, setSelection] = useState<{ account: string; organization: string }>();
  const me = current.data;

  const recheckSession = useEffectEvent(() => {
    if (me) current.reload();
  });
  useEffect(() => {
    recheckSession();
  }, [pathname]);

  let state: SessionState = { status: 'checking' };
  if (me) {
    const selectedOrganization = selection?.account === me.id ? selection.organization : undefined;
    const activeOrganization = me.duties.find((duty) => duty.organization_id === selectedOrganization) ?? me.duties[0];
    state = {
      status: 'authenticated',
      session: {
        me,
        emailCode,
        organization: activeOrganization?.organization_id ?? EMPTY_ID,
        manager: me.system_admin || me.duties.length > 0,
        selectOrganization: (id) => setSelection({ account: me.id, organization: id }),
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
