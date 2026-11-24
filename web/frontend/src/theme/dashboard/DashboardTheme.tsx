import type { ReactNode } from 'react';
import { ThemeProvider, type Theme } from '@mui/material/styles';
import {
  dataGridCustomizations,
  datePickersCustomizations,
  sidebarCustomizations,
  formInputCustomizations,
} from './index';

function dashboardTheme(theme: Theme): Theme {
  return {
    ...theme,
    components: {
      ...theme.components,
      ...dataGridCustomizations,
      ...datePickersCustomizations,
      ...sidebarCustomizations,
      ...formInputCustomizations,
    } as Theme['components'],
  };
}

export default function DashboardTheme({ children }: { children: ReactNode }) {
  return <ThemeProvider theme={dashboardTheme}>{children}</ThemeProvider>;
}
