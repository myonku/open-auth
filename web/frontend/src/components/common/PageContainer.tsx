import * as React from 'react';
import { styled } from '@mui/material/styles';
import Box from '@mui/material/Box';
import Breadcrumbs, { breadcrumbsClasses } from '@mui/material/Breadcrumbs';
import Container, { ContainerProps } from '@mui/material/Container';
import Button from '@mui/material/Button';
import IconButton from '@mui/material/IconButton';
import MuiLink from '@mui/material/Link';
import Skeleton from '@mui/material/Skeleton';
import Stack from '@mui/material/Stack';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import AdminPanelSettingsOutlined from '@mui/icons-material/AdminPanelSettingsOutlined';
import ArrowBackRounded from '@mui/icons-material/ArrowBackRounded';
import BadgeOutlined from '@mui/icons-material/BadgeOutlined';
import NavigateNextRoundedIcon from '@mui/icons-material/NavigateNextRounded';
import RefreshRounded from '@mui/icons-material/RefreshRounded';
import SwapHorizRounded from '@mui/icons-material/SwapHorizRounded';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { useWorkspace } from '../../router/workspaceContext';

const PageContentHeader = styled('header')(({ theme }) => ({
  display: 'grid',
  gridTemplateColumns: 'minmax(0, 1fr) auto',
  alignItems: 'center',
  gap: theme.spacing(1),
}));

const PageHeaderBreadcrumbs = styled(Breadcrumbs)(({ theme }) => ({
  margin: theme.spacing(1, 0),
  [`& .${breadcrumbsClasses.separator}`]: {
    color: (theme.vars || theme).palette.action.disabled,
    margin: 1,
  },
  [`& .${breadcrumbsClasses.ol}`]: {
    alignItems: 'center',
  },
}));

export interface Breadcrumb {
  title: string;
  path?: string;
}
type PageBack = { label?: string } & ({ to: string } | { onClick: () => void });

export interface PageContainerProps extends ContainerProps {
  children?: React.ReactNode;
  title?: string;
  breadcrumbs?: Breadcrumb[];
  onRefresh?: () => void;
  back?: PageBack;
  sourceLink?: { href: string; label: string };
  scopeTarget?: string;
}

function PageFrame({ children }: { children: React.ReactNode }) {
  return (
    <Container sx={{ flex: 1, display: 'flex', flexDirection: 'column', minWidth: 0 }}>
      <Stack sx={{ flex: 1, my: 2, minWidth: 0 }} spacing={2}>{children}</Stack>
    </Container>
  );
}

export function PageSkeleton({ label, scope, children }: {
  label: string;
  scope?: 'organization' | 'system';
  children?: React.ReactNode;
}) {
  return (
    <PageFrame>
      <Stack role="status" aria-label={label} spacing={2}>
        <Stack spacing={0.75}>
          <PageHeaderBreadcrumbs aria-hidden="true">
            <Skeleton animation="wave" width="7rem" height={22} />
          </PageHeaderBreadcrumbs>
          <PageContentHeader>
            <Skeleton animation="wave" variant="rounded" width="min(12rem, 100%)" height={26} />
            <Skeleton animation="wave" variant="rounded" width={40} height={40} />
          </PageContentHeader>
          {scope && <Skeleton animation="wave" variant="rounded" height={scope === 'organization' ? 46 : 30} />}
        </Stack>
        {children ?? <Skeleton animation="wave" variant="rounded" height={120} />}
      </Stack>
    </PageFrame>
  );
}

export default function PageContainer(props: PageContainerProps) {
  const { children, breadcrumbs, title, onRefresh, back, sourceLink, scopeTarget } = props;
  const [revision, setRevision] = React.useState(0);
  const { t } = useTranslation(['navigation', 'common']);
  const workspace = useWorkspace();
  const scope = workspace.kind === 'organization' ? { title: t('pages.orgWorkspace'), path: '/orgs' }
    : workspace.kind === 'system' ? { title: t('pages.system'), path: workspace.root } : undefined;
  const trail = scope && title !== scope.title && !breadcrumbs?.some((crumb) => crumb.path === scope.path)
    ? [scope, ...(breadcrumbs ?? [])] : breadcrumbs;
  const backLabel = back?.label ?? t('common:actions.back');
  const refreshLabel = t('common:actions.refresh');
  const refresh = onRefresh ?? (() => setRevision((value) => value + 1));

  return (
    <PageFrame>
      <Stack spacing={0.75}>
        <PageHeaderBreadcrumbs aria-label={t('breadcrumbs')} separator={<NavigateNextRoundedIcon fontSize="small" />}>
          {trail?.map((breadcrumb, index) => breadcrumb.path ? (
            <MuiLink key={index} component={Link} underline="hover" color="inherit" to={breadcrumb.path}>{breadcrumb.title}</MuiLink>
          ) : (
            <Typography key={index} aria-current={index === trail.length - 1 ? 'page' : undefined}
              sx={index === trail.length - 1 ? { color: 'text.primary', fontWeight: 600 } : undefined}>{breadcrumb.title}</Typography>
          ))}
        </PageHeaderBreadcrumbs>
        {title && <PageContentHeader>
          <Typography component="h1" variant="h4" tabIndex={-1} sx={{ minWidth: 0, overflowWrap: 'anywhere' }}>{title}</Typography>
          <Stack direction="row" spacing={1} sx={{ alignItems: 'center' }}>
            <Tooltip title={refreshLabel}>
              <IconButton size="medium" aria-label={refreshLabel} onClick={refresh}><RefreshRounded fontSize="small" /></IconButton>
            </Tooltip>
            {sourceLink && <Button href={sourceLink.href} variant="outlined" sx={{ whiteSpace: 'nowrap' }}>{sourceLink.label}</Button>}
            {back && ('to' in back ? (
              <Button variant="contained" component={Link} to={back.to} startIcon={<ArrowBackRounded />} sx={{ whiteSpace: 'nowrap' }}>
                {backLabel}
              </Button>
            ) : (
              <Button variant="contained" onClick={back.onClick} startIcon={<ArrowBackRounded />} sx={{ whiteSpace: 'nowrap' }}>
                {backLabel}
              </Button>
            ))}
          </Stack>
        </PageContentHeader>}
        {workspace.kind !== 'personal' && (
          <Stack direction="row" useFlexGap sx={{
            mt: 0.5, px: 1.25, py: 0.5, gap: 1, flexWrap: 'wrap', alignItems: 'center',
            border: 1, borderColor: 'divider', borderInlineStartWidth: 3,
            borderInlineStartColor: (theme) => workspace.kind === 'organization'
              ? (theme.vars || theme).palette.primary.main : (theme.vars || theme).palette.text.secondary,
            borderRadius: 1, bgcolor: 'background.paper',
          }}>
            {workspace.kind === 'organization'
              ? <BadgeOutlined fontSize="small" sx={{ color: 'primary.main' }} />
              : <AdminPanelSettingsOutlined fontSize="small" color="action" />}
            <Typography variant="body2" sx={{ fontWeight: 600, minWidth: 0, overflowWrap: 'anywhere' }}>
              {workspace.kind === 'organization' ? t('scope.actingOrganization') + ' · ' + workspace.name : t('scope.systemWorkspace')}
            </Typography>
            {scopeTarget && <Typography variant="body2" color="text.secondary" sx={{ minWidth: 0, overflowWrap: 'anywhere' }}>
              {t('scope.currentTarget')} · {scopeTarget}
            </Typography>}
            {workspace.kind === 'organization' && (
              <Button component={Link} to="/orgs" variant="outlined" size="small" startIcon={<SwapHorizRounded />}
                sx={{ ml: 'auto' }}>{t('scope.switchOrganization')}</Button>
            )}
          </Stack>
        )}
      </Stack>
      <Box key={revision} sx={{ flex: 1, minWidth: 0, display: 'flex', flexDirection: 'column', gap: 2 }}>{children}</Box>
    </PageFrame>
  );
}
