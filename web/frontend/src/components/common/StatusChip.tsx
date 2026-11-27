import Chip from '@mui/material/Chip';
import { useDomainLabel } from '../../i18n/useDomainLabel';

type Severity = 'success' | 'info' | 'warning' | 'error';

const statusColors: Readonly<Partial<Record<string, Severity>>> = {
  active: 'success',
  approved: 'success',
  success: 'success',
  sent: 'success',
  reconciled: 'success',
  online: 'success',
  draft: 'info',
  accepted: 'info',
  pending: 'warning',
  provisioning: 'warning',
  paused: 'warning',
  mail_pending: 'warning',
  denied: 'warning',
  offline: 'warning',
  frozen: 'error',
  rejected: 'error',
  invalid: 'error',
  error: 'error',
  failed: 'error',
};

export function statusSeverity(state: string) {
  return Object.hasOwn(statusColors, state) ? statusColors[state] : undefined;
}

export default function StatusChip({ state, label }: { state: string; label?: string }) {
  const domainLabel = useDomainLabel();
  return <Chip size="small" variant="outlined" color={statusSeverity(state) ?? 'default'} label={label ?? domainLabel(state)} />;
}
