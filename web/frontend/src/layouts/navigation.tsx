import type { ReactNode } from 'react';
import HomeRounded from '@mui/icons-material/HomeRounded';
import LayersRounded from '@mui/icons-material/LayersRounded';
import DescriptionRounded from '@mui/icons-material/DescriptionRounded';
import ArticleRounded from '@mui/icons-material/ArticleRounded';
import ListAltRounded from '@mui/icons-material/ListAltRounded';
import PersonAddRounded from '@mui/icons-material/PersonAddRounded';
import AccountCircleRounded from '@mui/icons-material/AccountCircleRounded';
import FactCheckRounded from '@mui/icons-material/FactCheckRounded';
import AccountTreeRounded from '@mui/icons-material/AccountTreeRounded';
import AppsRounded from '@mui/icons-material/AppsRounded';
import ReceiptLongOutlined from '@mui/icons-material/ReceiptLongOutlined';
import GroupOutlined from '@mui/icons-material/GroupOutlined';
import BadgeOutlined from '@mui/icons-material/BadgeOutlined';
import AdminPanelSettingsOutlined from '@mui/icons-material/AdminPanelSettingsOutlined';
import type { Me } from '../api/management';
import { orgPath } from '../router/workspaceContext';

interface NavigationItem {
  titleKey: (typeof pageKeys)[keyof typeof pageKeys];
  path: string;
  icon: ReactNode;
  children?: NavigationItem[];
}

export interface NavigationGroup {
  id: 'public' | 'personal' | 'organization' | 'system';
  items: NavigationItem[];
}

const pageKeys = {
  '/': 'pages.overview',
  '/onboarding': 'pages.onboarding',
  '/onboarding/guide': 'pages.guide',
  '/onboarding/protocol': 'pages.protocol',
  '/register': 'pages.register',
  '/account': 'pages.profile',
  '/account/requests': 'pages.personalRequests',
  '/account/organizations': 'pages.browseOrganizations',
  '/account/applications': 'pages.personalApplications',
  '/orgs': 'pages.chooseOrganization',
  '/system': 'pages.system',
  '/system/organizations': 'pages.organizations',
  '/system/accounts': 'pages.accounts',
  '/system/registrations': 'pages.registrations',
  '/system/approvals': 'pages.approvals',
  '/system/audit': 'pages.audit',
  orgOverview: 'pages.orgOverview',
  members: 'pages.members',
  duties: 'pages.duties',
  grants: 'pages.grants',
} as const;

function item(path: keyof typeof pageKeys, icon: ReactNode, children?: NavigationItem[]): NavigationItem {
  return { path, titleKey: pageKeys[path], icon, children };
}

const publicItems = [
  item('/', <HomeRounded />),
  item('/onboarding', <LayersRounded />, [
    item('/onboarding', <ListAltRounded />),
    item('/onboarding/guide', <DescriptionRounded />),
    item('/onboarding/protocol', <ArticleRounded />),
  ]),
];

export function dashboardNavigation(me: Me | undefined, actingOrgId: string | undefined, showRegister: boolean): NavigationGroup[] {
  const navigation: NavigationGroup[] = [{
    id: 'public',
    items: showRegister ? [...publicItems, item('/register', <PersonAddRounded />)] : publicItems,
  }];
  if (!me) return navigation;

  navigation.push({
    id: 'personal',
    items: [
      item('/account', <AccountCircleRounded />),
      ...(me.system_admin ? [item('/system', <AdminPanelSettingsOutlined />)] : [
        item('/account/requests', <FactCheckRounded />),
        item('/account/organizations', <AccountTreeRounded />),
        item('/account/applications', <AppsRounded />),
      ]),
    ],
  });
  if (me.duties.length) {
    const root = actingOrgId && orgPath(actingOrgId);
    navigation.push({
      id: 'organization',
      items: [item('/orgs', <AccountTreeRounded />), ...(root ? [
        { path: root, titleKey: pageKeys.orgOverview, icon: <HomeRounded /> },
        { path: root + '/members', titleKey: pageKeys.members, icon: <GroupOutlined /> },
        { path: root + '/duties', titleKey: pageKeys.duties, icon: <BadgeOutlined /> },
        { path: root + '/approvals', titleKey: pageKeys['/system/approvals'], icon: <FactCheckRounded /> },
        { path: root + '/grants', titleKey: pageKeys.grants, icon: <AppsRounded /> },
        { path: root + '/audit', titleKey: pageKeys['/system/audit'], icon: <ReceiptLongOutlined /> },
      ] : []),
    ],
    });
  }
  if (me.system_admin) {
    navigation.push({
      id: 'system',
      items: [
        item('/system/organizations', <AccountTreeRounded />),
        item('/system/accounts', <GroupOutlined />),
        item('/system/registrations', <AppsRounded />),
        item('/system/approvals', <FactCheckRounded />),
        item('/system/audit', <ReceiptLongOutlined />),
      ],
    });
  }
  return navigation;
}
