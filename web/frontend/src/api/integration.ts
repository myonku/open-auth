export const integrationPath = '/v2/public/integration';

export interface IntegrationDirectory {
  version: string;
  status: string;
  documents: { id: string; title: string; path: string }[];
}

export const documents = {
  guide: {
    route: '/onboarding/guide',
    path: integrationPath + '/guide.md',
  },
  protocol: {
    route: '/onboarding/protocol',
    path: integrationPath + '/protocol.md',
  },
};
