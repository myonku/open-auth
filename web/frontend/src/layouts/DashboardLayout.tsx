import * as React from 'react';
import { useTheme } from '@mui/material/styles';
import useMediaQuery from '@mui/material/useMediaQuery';
import Box from '@mui/material/Box';
import Toolbar from '@mui/material/Toolbar';
import { Outlet } from 'react-router';
import useContentScroll from './useContentScroll';
import AppHeader from './AppHeader';
import DashboardSidebar from './DashboardSidebar';
import type { NavigationGroup } from './navigation';

export default function DashboardLayout({ navigation, actions, children }: {
  navigation: NavigationGroup[];
  actions?: React.ReactNode;
  children?: React.ReactNode;
}) {
  const theme = useTheme();

  const [isDesktopNavigationExpanded, setIsDesktopNavigationExpanded] =
    React.useState(true);
  const [isMobileNavigationExpanded, setIsMobileNavigationExpanded] =
    React.useState(false);

  const isOverMdViewport = useMediaQuery(theme.breakpoints.up('md'));

  const isNavigationExpanded = isOverMdViewport
    ? isDesktopNavigationExpanded
    : isMobileNavigationExpanded;

  const setIsNavigationExpanded = React.useCallback(
    (newExpanded: boolean) => {
      if (isOverMdViewport) {
        setIsDesktopNavigationExpanded(newExpanded);
      } else {
        setIsMobileNavigationExpanded(newExpanded);
      }
    },
    [
      isOverMdViewport,
      setIsDesktopNavigationExpanded,
      setIsMobileNavigationExpanded,
    ],
  );

  const layoutRef = React.useRef<HTMLDivElement>(null);
  const { main, onScroll } = useContentScroll();

  return (
    <Box
      ref={layoutRef}
      sx={{
        position: 'relative',
        display: 'flex',
        overflow: 'hidden',
        height: 'calc((1 - var(--template-frame-height, 0)) * 100dvh)',
        width: '100%',
      }}
    >
      <AppHeader
        menu={{ expanded: isNavigationExpanded, onToggle: setIsNavigationExpanded }}
        actions={actions}
      />
      <DashboardSidebar
        expanded={isNavigationExpanded}
        navigation={navigation}
        setExpanded={setIsNavigationExpanded}
        container={layoutRef?.current ?? undefined}
      />
      <Box
        sx={{
          display: 'flex',
          flexDirection: 'column',
          flex: 1,
          minWidth: 0,
        }}
      >
        <Toolbar sx={{ displayPrint: 'none' }} />
        <Box
          component="main"
          ref={main}
          tabIndex={-1}
          onScroll={onScroll}
          sx={{
            display: 'flex',
            flexDirection: 'column',
            flex: 1,
            overflow: 'auto',
          }}
        >
          {children ?? <Outlet />}
        </Box>
      </Box>
    </Box>
  );
}
