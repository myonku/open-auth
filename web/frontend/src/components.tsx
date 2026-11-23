import { useEffect, useRef, useState, type FormEvent, type ReactNode } from "react";
import { Alert, Box, Button, Card, CircularProgress, Container, Stack, Table, TableBody, TableCell, TableContainer, TableHead, TableRow, Typography } from "@mui/material";
import { styled } from "@mui/material/styles";
import { ApiError, api } from "./api";

// Card and background adapted from the MUI v9.5.0 Sign In and Sign Up templates (MIT).
const AuthCard = styled(Card)(({ theme }) => ({
  display: "flex",
  flexDirection: "column",
  alignSelf: "center",
  width: "100%",
  padding: theme.spacing(4),
  gap: theme.spacing(2),
  margin: "auto",
  [theme.breakpoints.up("sm")]: { maxWidth: "450px" },
  boxShadow: "hsla(220, 30%, 5%, 0.05) 0px 5px 15px 0px, hsla(220, 25%, 10%, 0.05) 0px 15px 35px -5px",
  ...theme.applyStyles("dark", {
    boxShadow: "hsla(220, 30%, 5%, 0.5) 0px 5px 15px 0px, hsla(220, 25%, 10%, 0.08) 0px 15px 35px -5px",
  }),
}));

const AuthContainer = styled("main")(({ theme }) => ({
  display: "flex",
  flexDirection: "column",
  minHeight: "100dvh",
  padding: theme.spacing(2),
  [theme.breakpoints.up("sm")]: { padding: theme.spacing(4) },
  backgroundImage: "radial-gradient(ellipse at 50% 50%, hsl(210, 100%, 97%), hsl(0, 0%, 100%))",
  ...theme.applyStyles("dark", {
    backgroundImage: "radial-gradient(at 50% 50%, hsla(210, 100%, 16%, 0.5), hsl(220, 30%, 5%))",
  }),
}));

export function AuthPage({ title, children }: { title: string; children: ReactNode }) {
  return (
    <AuthContainer>
      <AuthCard variant="outlined">
        <Typography component="a" href="/" variant="subtitle1" color="primary" sx={{ textDecoration: "none", alignSelf: "start" }}>
          OpenAuth
        </Typography>
        <Typography component="h1" variant="h4" sx={{ fontSize: "clamp(1.75rem, 10vw, 2.15rem)" }}>
          {title}
        </Typography>
        {children}
      </AuthCard>
    </AuthContainer>
  );
}

export function Page({ title, actions, children }: { title: string; actions?: ReactNode; children: ReactNode }) {
  return (
    <Stack spacing={3}>
      <Stack direction={{ xs: "column", sm: "row" }} sx={{ gap: 2, alignItems: { sm: "center" }, justifyContent: "space-between" }}>
        <Typography variant="h4" component="h1">{title}</Typography>
        {actions}
      </Stack>
      {children}
    </Stack>
  );
}

export function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <Card variant="outlined" sx={{ p: { xs: 2, sm: 3 } }}>
      <Stack spacing={2}>
        <Typography variant="h6" component="h2">{title}</Typography>
        {children}
      </Stack>
    </Card>
  );
}

export function Records({ columns, rows }: { columns: string[]; rows: { key: string; cells: ReactNode[] }[] }) {
  if (!rows.length) return <Typography color="text.secondary">暂无记录</Typography>;
  return (
    <TableContainer>
      <Table size="small">
        <TableHead><TableRow>{columns.map((name) => <TableCell key={name} scope="col">{name}</TableCell>)}</TableRow></TableHead>
        <TableBody>{rows.map((row) => (
          <TableRow hover key={row.key}>
            {row.cells.map((cell, index) => (
              <TableCell key={columns[index]} component={index === 0 ? "th" : "td"} scope={index === 0 ? "row" : undefined}>{cell}</TableCell>
            ))}
          </TableRow>
        ))}</TableBody>
      </Table>
    </TableContainer>
  );
}

export function Failure({ error }: { error: unknown }) {
  const info = error instanceof ApiError ? error.requestID : "";
  return <Alert severity="error">{error instanceof Error ? error.message : "服务暂时不可用。"}{info && <Box component="span" sx={{ display: "block", overflowWrap: "anywhere" }}>请求编号 {info}</Box>}</Alert>;
}

export function Query<T>({ query, children }: { query: QueryState<T>; children: (data: T) => ReactNode }) {
  if (query.phase === "loading") return <CircularProgress size={24} aria-label="正在加载" />;
  if (query.phase === "failed") return <Failure error={query.error} />;
  return children(query.data);
}

type QueryState<T> = { phase: "loading" } | { phase: "ready"; data: T } | { phase: "failed"; error: unknown };

export function useQuery<T>(path: string, version = 0): QueryState<T> {
  const [query, setQuery] = useState<{ path: string; version: number; value: QueryState<T> }>({
    path, version, value: { phase: "loading" },
  });
  useEffect(() => {
    let current = true;
    api<T>(path).then(
      (data) => { if (current) setQuery({ path, version, value: { phase: "ready", data } }); },
      (error: unknown) => { if (current) setQuery({ path, version, value: { phase: "failed", error } }); },
    );
    return () => { current = false; };
  }, [path, version]);
  return query.path === path && query.version === version ? query.value : { phase: "loading" };
}

export function Form({ endpoint, data, children, action, onResult, onConflict, confirm, publicRoute }: {
  endpoint: string; data: (form: FormData) => unknown; children: ReactNode; action: string;
  onResult: (value: import("./api").Result) => void; onConflict?: () => void;
  confirm?: string; publicRoute?: boolean;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [key, setKey] = useState(() => crypto.randomUUID());
  const [uncertain, setUncertain] = useState(false);
  const pending = useRef<unknown>(null);
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || (confirm && !window.confirm(confirm))) return;
    const form = event.currentTarget;
    setBusy(true);
    setError(undefined);
    try {
      if (!uncertain) pending.current = data(new FormData(form));
      let value: import("./api").Result | undefined;
      if (uncertain && !publicRoute) {
        try {
          value = await api<import("./api").Result>("/management/operations/by-key/" + encodeURIComponent(key));
        } catch (failure) {
          if (!(failure instanceof ApiError) || failure.status !== 404) throw failure;
        }
      }
      value ??= await api<import("./api").Result>(endpoint, { data: pending.current, key });
      pending.current = null;
      form.reset();
      setUncertain(false);
      setKey(crypto.randomUUID());
      onResult(value);
    } catch (failure) {
      setError(failure);
      if (!(failure instanceof ApiError) || failure.status >= 500) {
        setUncertain(true);
      } else {
        setUncertain(false);
        pending.current = null;
        setKey(crypto.randomUUID());
        if (failure.status === 409 || failure.status === 403) onConflict?.();
      }
    } finally {
      setBusy(false);
    }
  }
  return (
    <Stack component="form" spacing={2} onSubmit={submit}>
      {error !== undefined && <Failure error={error} />}
      {uncertain && <Alert severity="warning">提交结果待确认。保留原输入可再次确认同一次提交。</Alert>}
      <Stack component="fieldset" spacing={2} disabled={busy || uncertain}
        sx={{ minWidth: 0, p: 0, m: 0, border: 0 }}>
        {children}
      </Stack>
      <Button type="submit" disabled={busy} variant="contained" fullWidth={publicRoute}
        sx={{ alignSelf: publicRoute ? "stretch" : "flex-start" }}>
        {busy ? "正在提交…" : uncertain ? "确认提交结果" : action}
      </Button>
    </Stack>
  );
}

export function SignedOut({ path }: { path: string }) {
  return (
    <Container maxWidth="sm">
      <Stack spacing={2} sx={{ pt: { xs: 4, sm: 9 } }}>
        <Typography component="h1" variant="h4">请先登录</Typography>
        <Button variant="contained" href={"/platform/login?return=" + encodeURIComponent(path)} sx={{ alignSelf: "start" }}>登录 OpenAuth</Button>
      </Stack>
    </Container>
  );
}

export function textValue(form: FormData, key: string) {
  return String(form.get(key) ?? "");
}
