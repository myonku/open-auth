import AccountTreeRounded from '@mui/icons-material/AccountTreeRounded';
import AppsRounded from '@mui/icons-material/AppsRounded';
import FactCheckRounded from '@mui/icons-material/FactCheckRounded';
import GroupOutlined from '@mui/icons-material/GroupOutlined';
import ReceiptLongOutlined from '@mui/icons-material/ReceiptLongOutlined';
import { useTranslation } from 'react-i18next';
import PageContainer from '../../components/common/PageContainer';
import WorkspaceLinks from '../../components/common/WorkspaceLinks';

export default function SystemHome() {
  const { t } = useTranslation('navigation');
  const title = t('pages.system');
  return (
    <PageContainer title={title} breadcrumbs={[{ title: t('pages.account'), path: '/account' }, { title }]}>
      <WorkspaceLinks items={[
        { title: t('pages.organizations'), description: t('entry.systemOrganizations'), path: '/system/organizations', icon: <AccountTreeRounded fontSize="small" /> },
        { title: t('pages.accounts'), description: t('entry.systemAccounts'), path: '/system/accounts', icon: <GroupOutlined fontSize="small" /> },
        { title: t('pages.registrations'), description: t('entry.systemRegistrations'), path: '/system/registrations', icon: <AppsRounded fontSize="small" /> },
        { title: t('pages.approvals'), description: t('entry.systemApprovals'), path: '/system/approvals', icon: <FactCheckRounded fontSize="small" /> },
        { title: t('pages.audit'), description: t('entry.systemAudit'), path: '/system/audit', icon: <ReceiptLongOutlined fontSize="small" /> },
      ]} />
    </PageContainer>
  );
}
