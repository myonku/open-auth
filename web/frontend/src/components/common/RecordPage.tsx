import type { ReactNode } from 'react';
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Paper from '@mui/material/Paper';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import PageContainer, { type Breadcrumb } from './PageContainer';
import type { RecordAction } from './RecordsGrid';

type ParentPage = Breadcrumb & { path: string };

export function recordPath(path: string, params: Record<string, string>) {
  return path + '?' + new URLSearchParams(params).toString();
}

export function RecordFields({ fields }: { fields: { label: string; value?: ReactNode }[] }) {
  return (
    <Paper component="dl" variant="outlined" sx={{
      m: 0, p: { xs: 1.5, sm: 2 }, minWidth: 0, display: 'grid',
      gridTemplateColumns: 'repeat(auto-fit, minmax(min(100%, 15rem), 1fr))', columnGap: 2, rowGap: 1.5,
    }}>
      {fields.map(({ label, value }) => (
        <Box key={label} component="div" sx={{ minWidth: 0 }}>
          <Typography component="dt" variant="caption" color="text.secondary">{label}</Typography>
          <Typography component="dd" variant="body2" sx={{ m: 0, mt: 0.25, overflowWrap: 'anywhere' }}>
            {value === '' || value == null ? '—' : value}
          </Typography>
        </Box>
      ))}
    </Paper>
  );
}

export function RecordMissing() {
  const { t } = useTranslation('common');
  return <Alert severity="info">{t('feedback.recordUnavailable')}</Alert>;
}

export function RecordActionButtons({ actions, emphasizeFirst = false }: { actions: RecordAction[]; emphasizeFirst?: boolean }) {
  return (
    <Stack direction="row" useFlexGap sx={{ flexWrap: 'wrap', justifyContent: 'flex-end', gap: 1 }}>
      {actions.map(({ id, icon, label, onClick, color }, index) => (
        <Button key={id} startIcon={icon} onClick={onClick} color={color}
          variant={emphasizeFirst && index === 0 && !color ? 'contained' : 'outlined'}>{label}</Button>
      ))}
    </Stack>
  );
}

export default function RecordPage({ title, parent, ancestors = [], returnToParent = true, onRefresh, scopeTarget, children }: {
  title: string;
  parent: ParentPage;
  ancestors?: Breadcrumb[];
  returnToParent?: boolean;
  onRefresh?: () => void;
  scopeTarget?: string;
  children: ReactNode;
}) {
  return (
    <PageContainer title={title} breadcrumbs={[...ancestors, parent, { title }]} scopeTarget={scopeTarget}
      onRefresh={onRefresh} back={returnToParent ? { to: parent.path } : undefined}>
      <Stack spacing={2}>{children}</Stack>
    </PageContainer>
  );
}
