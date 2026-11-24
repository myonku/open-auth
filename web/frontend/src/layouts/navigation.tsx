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

interface NavigationItem {
  titleKey: (typeof pageKeys)[keyof typeof pageKeys];
  path: string;
  icon: ReactNode;
  children?: NavigationItem[];
}

export interface NavigationGroup {
  id: 'public' | 'workspace';
  items: NavigationItem[];
}

const pageKeys = {
  '/': 'pages.overview',
  '/onboarding': 'pages.onboarding',
  '/onboarding/guide': 'pages.guide',
  '/onboarding/protocol': 'pages.protocol',
  '/register': 'pages.register',
  '/account': 'pages.account',
  '/approvals': 'pages.approvals',
  '/organizations': 'pages.organizations',
  '/applications': 'pages.applications',
} as const;

function item(path: keyof typeof pageKeys, icon: ReactNode, children?: NavigationItem[]): NavigationItem {
  return { path, titleKey: pageKeys[path], icon, children };
}

export const publicNavigation: NavigationGroup[] = [{
  id: 'public',
  items: [
    item('/', <HomeRounded />),
    item('/onboarding', <LayersRounded />, [
      item('/onboarding', <ListAltRounded />),
      item('/onboarding/guide', <DescriptionRounded />),
      item('/onboarding/protocol', <ArticleRounded />),
    ]),
    item('/register', <PersonAddRounded />),
  ],
}];

export function consoleNavigation(manager: boolean): NavigationGroup[] {
  return [
    ...publicNavigation,
    {
      id: 'workspace',
      items: [
        item('/account', <AccountCircleRounded />),
        item('/approvals', <FactCheckRounded />),
        ...(manager ? [
          item('/organizations', <AccountTreeRounded />),
          item('/applications', <AppsRounded />),
        ] : []),
      ],
    },
  ];
}
