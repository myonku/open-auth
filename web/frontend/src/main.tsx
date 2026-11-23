import { lazy, Suspense, useState } from "react";
import { createRoot } from "react-dom/client";
import { CacheProvider } from "@emotion/react";
import createCache from "@emotion/cache";
import { Alert, Button, CircularProgress, CssBaseline, MenuItem, Stack, TextField } from "@mui/material";
import "@fontsource/inter/latin-400.css";
import "@fontsource/inter/latin-500.css";
import "@fontsource/inter/latin-600.css";
import "@fontsource/inter/latin-700.css";
import { api, ApiError, emptyID, type Me } from "./api";
import { AuthPage, Failure, SignedOut, useQuery } from "./components";
import AppTheme from "./theme/AppTheme";
import { DashboardLayout } from "./layouts/DashboardLayout";
import { PlatformOverview } from "./views/PlatformOverview";
import { ChangePassword, CredentialAction, EmailBinding, EmailConfirmation, meta, Recovery, SignIn, SignOut } from "./views/Credentials";

const Register = lazy(() => import("./views/Registration").then((m) => ({ default: m.Register })));
const AccountPage = lazy(() => import("./views/Management").then((m) => ({ default: m.AccountPage })));
const ApplicationsPage = lazy(() => import("./views/Management").then((m) => ({ default: m.ApplicationsPage })));
const ApprovalsPage = lazy(() => import("./views/Management").then((m) => ({ default: m.ApprovalsPage })));
const OrganizationPage = lazy(() => import("./views/Management").then((m) => ({ default: m.OrganizationPage })));

const path = location.pathname;
const container = document.getElementById("root");
if (!container) throw new Error("Missing frontend root");

const cache = createCache({ key: "mui", nonce: meta("csp-nonce") || undefined });
createRoot(container).render(
  <CacheProvider value={cache}>
    <AppTheme>
      <CssBaseline enableColorScheme />
      <Suspense fallback={<CircularProgress aria-label="正在加载页面" />}><App /></Suspense>
    </AppTheme>
  </CacheProvider>,
);

function App() {
  if (meta("login-interaction")) return <SignIn />;
  if (meta("logout-confirmation")) return <SignOut />;
  if (path === "/register") return <Register />;
  if (path === "/credentials/recovery") return <Recovery />;
  if (path === "/credentials/action") return <CredentialAction />;
  if (path === "/credentials/email-confirm") return <EmailConfirmation />;
  if (path === "/") return <DashboardLayout current="/" guest actions={<Button href="/platform/login" variant="contained">登录</Button>}>
    <PlatformOverview />
  </DashboardLayout>;
  return <Protected />;
}

function Protected() {
  const [version, setVersion] = useState(0);
  const [selected, setSelected] = useState("");
  const [logoutError, setLogoutError] = useState<unknown>(null);
  const me = useQuery<Me>("/management/me", version);
  if (me.phase === "loading") return <Stack sx={{ alignItems: "center", pt: 6 }}><CircularProgress aria-label="正在核验会话" /></Stack>;
  if (me.phase === "failed") {
    if (me.error instanceof ApiError && me.error.status === 401) {
      return <SignedOut path={path.startsWith("/credentials/") ? "/account" : path} />;
    }
    return <AuthPage title="暂时无法访问"><Failure error={me.error} /><Button onClick={() => setVersion((v) => v + 1)}>重试</Button></AuthPage>;
  }
  const user = me.data;
  if (path === "/credentials/password") return <ChangePassword />;
  if (path === "/credentials/email") return <EmailBinding email={user.email} />;
  const org = (user.duties.some((d) => d.organization_id === selected) && selected) || user.duties[0]?.organization_id || emptyID;
  const manager = user.system_admin || user.duties.length > 0;
  const refresh = () => setVersion((v) => v + 1);
  async function logout() {
    try {
      await api("/platform/logout", { data: {}, key: crypto.randomUUID() });
      location.assign("/");
    } catch (error) {
      setLogoutError(error);
    }
  }
  return (
    <DashboardLayout current={path} manager={manager} actions={
      <Stack direction="row" sx={{ ml: "auto", gap: 1, alignItems: "center" }}>
        {user.duties.length > 1 && <TextField select label="履职组织" size="small" value={org} onChange={(e) => setSelected(e.target.value)}
          sx={{ minWidth: { xs: 100, sm: 150 }, maxWidth: 240 }}>
          {user.duties.map((r) => <MenuItem key={r.id} value={r.organization_id}>{r.name}</MenuItem>)}
        </TextField>}
        <Button onClick={logout} sx={{ flexShrink: 0 }}>退出登录</Button>
      </Stack>
    }>
      {logoutError !== null && <Failure error={logoutError} />}
      <Stack key={user.id + ":" + org} spacing={3}>
        {path === "/account" && <AccountPage me={user} refresh={refresh} />}
        {path === "/approvals" && <ApprovalsPage me={user} org={org} />}
        {path === "/organizations" && (manager ? <OrganizationPage me={user} org={org} /> : <Alert severity="warning">当前账号无组织管理职责。</Alert>)}
        {path === "/applications" && (manager ? <ApplicationsPage me={user} org={org} /> : <Alert severity="warning">当前账号无应用管理职责。</Alert>)}
      </Stack>
    </DashboardLayout>
  );
}
