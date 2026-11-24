import { useRef, useState, type FormEvent, type ReactNode } from 'react';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import { useTranslation } from 'react-i18next';
import { ApiError, get, post } from '../../api/client';
import type { Result } from '../../api/management';
import { Failure } from '../common/Feedback';
import { useDialogs } from '../../hooks/useDialogs/useDialogs';

interface MutationFormProps {
  endpoint: string;
  fields: (form: FormData) => object;
  children?: ReactNode;
  action: string;
  onSuccess: (result: Result) => void;
  onConflict?: () => void;
  lookupReceipt?: boolean;
  confirm?: string;
}

export default function MutationForm({
  endpoint, fields, children, action, onSuccess, onConflict, lookupReceipt, confirm,
}: MutationFormProps) {
  const { t } = useTranslation('common');
  const dialogs = useDialogs();
  const inFlight = useRef(false);
  const pending = useRef<{ key: string; data: object } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [uncertain, setUncertain] = useState(false);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (inFlight.current) return;

    inFlight.current = true;
    const form = event.currentTarget;
    setBusy(true);
    try {
      if (!pending.current && confirm && !await dialogs.confirm(confirm, { title: action })) return;

      setError(undefined);
      let result: Result;
      if (lookupReceipt && pending.current) {
        result = await get<Result>('/management/operations/by-key/' + encodeURIComponent(pending.current.key));
      } else {

        pending.current ??= { key: crypto.randomUUID(), data: fields(new FormData(form)) };
        result = await post<Result>(endpoint, pending.current.data, pending.current.key);
      }
      pending.current = null;
      setUncertain(false);
      form.reset();
      onSuccess(result);
    } catch (failure) {
      if ((lookupReceipt && uncertain && failure instanceof ApiError && failure.status === 404) ||
          !(failure instanceof ApiError) || failure.status >= 500) {
        setUncertain(Boolean(pending.current));
        setError(lookupReceipt && uncertain && failure instanceof ApiError && failure.status === 404 ? undefined : failure);
      } else {
        pending.current = null;
        setUncertain(false);
        setError(failure);
        if (failure.status === 409) onConflict?.();
      }
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  }

  return (
    <Box component="form" onSubmit={submit} sx={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
      {error !== undefined && <Failure error={error} />}
      {uncertain && (
        <Alert severity="warning">
          {t(lookupReceipt ? 'feedback.receiptPending' : 'feedback.retryPending')}
        </Alert>
      )}
      <div inert={busy || uncertain}>
        <Box sx={{ display: 'flex', flexDirection: 'column', gap: 2 }}>{children}</Box>
      </div>
      <Button fullWidth variant="contained" type="submit" disabled={busy}>
        {busy ? t('feedback.processing') : uncertain ? t(lookupReceipt ? 'feedback.checkReceipt' : 'feedback.retrySubmit') : action}
      </Button>
    </Box>
  );
}

export function text(form: FormData, name: string) {
  return String(form.get(name) ?? '');
}
