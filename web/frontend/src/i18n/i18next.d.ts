import type { defaultNamespace } from './index';
import type zhCN from './zh-CN';

declare module 'i18next' {
  interface CustomTypeOptions {
    defaultNS: typeof defaultNamespace;
    resources: typeof zhCN;
    enableSelector: false;
    strictKeyChecks: true;
  }
}
