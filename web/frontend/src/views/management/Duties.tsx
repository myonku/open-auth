import { useState } from 'react';
import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useTranslation } from 'react-i18next';
import { useParams } from 'react-router';
import { scoped, type Member, type OrganizationDetail, type Result } from '../../api/management';
import ActionDialog from '../../components/common/ActionDialog';
import { Resource } from '../../components/common/Feedback';
import PageContainer from '../../components/common/PageContainer';
import RecordsGrid from '../../components/common/RecordsGrid';
import ResultDialog from '../../components/common/ResultDialog';
import StatusChip from '../../components/common/StatusChip';
import { useResource } from '../../hooks/useResource';
import { useSession } from '../../router/session';
import { useWorkspace } from '../../router/workspaceContext';
import { ChangeDuty } from './OrganizationForms';

export default function Duties() {
  const { orgId } = useParams();
  const { actingOrgId } = useWorkspace();
  return <DutyDirectory key={orgId ?? actingOrgId} org={orgId?.toLowerCase() ?? actingOrgId} />;
}

function DutyDirectory({ org }: { org: string }) {
  const { t } = useTranslation(['management', 'common', 'navigation']);
  const { me, reload } = useSession();
  const workspace = useWorkspace();
  const system = workspace.kind === 'system';
  const [changing, setChanging] = useState(false);
  const [result, setResult] = useState<Result>();
  const organization = useResource<OrganizationDetail>(scoped('organizations/' + org, workspace.actingOrgId));
  const duties = useResource<Member[]>(scoped('duties', org));
  const title = t('navigation:pages.duties');
  const purpose = t(system ? 'workspace.systemDuty' : 'workspace.rootDuty');
  const parentPath = system ? '/system/organizations/' + org : workspace.root;
  const refresh = () => { duties.reload(); organization.reload(); reload(); };

  return (
    <PageContainer title={title} onRefresh={refresh} scopeTarget={system ? organization.data?.name : undefined}
      back={system ? { to: parentPath } : undefined} breadcrumbs={[
      { title: organization.data?.name ?? t('fields.organization'), path: parentPath }, { title },
    ]}>
      <Resource query={organization} loadingShape="fields">{(target) => (
        <Stack spacing={2}>
          {target.in_custody && <Alert severity="warning">{t('workspace.custody')}</Alert>}
          {target.state === 'active' && <Typography variant="body2">{purpose}</Typography>}
          <RecordsGrid rows={duties.data ?? []} loading={duties.loading} error={duties.error} onRefresh={refresh}
            columns={[
              { field: 'display_name', headerName: t('organizations.columns.administrator'), flex: 1, minWidth: 130 },
              { field: 'state', headerName: t('fields.state'), minWidth: 120, display: 'flex',
                renderCell: ({ row }) => <Stack direction="row" spacing={0.5}><StatusChip state={row.state} />{row.frozen && <StatusChip state="frozen" />}</Stack> },
              { field: 'login_name', headerName: t('common:fields.loginName'), minWidth: 150 },
              { field: 'membership_id', headerName: t('organizations.columns.dutyId'), minWidth: 260 },
            ]}
            actions={target.state === 'active' && <Button variant="contained" onClick={() => setChanging(true)}>{t('organizations.actions.changeDuty')}</Button>} />
        </Stack>
      )}</Resource>
      {changing && <ActionDialog title={purpose} onClose={() => setChanging(false)}>
        <Resource query={duties}>{(data) => <ChangeDuty org={org} allowRemove={system}
          duties={data.filter((row) => row.id !== me.id).map((row) => ({ id: row.membership_id, display_name: row.display_name }))}
          onConflict={refresh} onSuccess={(value) => { setChanging(false); setResult(value); refresh(); }} />}</Resource>
      </ActionDialog>}
      {result && <ResultDialog result={result} onClose={() => setResult(undefined)} />}
    </PageContainer>
  );
}
