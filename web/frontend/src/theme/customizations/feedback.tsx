import { Theme, Components } from '@mui/material/styles';
import { iconButtonClasses } from '@mui/material/IconButton';
import { gray } from '../themePrimitives';

/* eslint-disable import/prefer-default-export */
export const feedbackCustomizations: Components<Theme> = {
  MuiAlert: {
    styleOverrides: {
      root: { borderRadius: 10 },
      action: ({ theme }) => ({
        [`& .${iconButtonClasses.root}`]: {
          border: 0,
          borderRadius: '50%',
          color: 'inherit',
          backgroundColor: 'transparent',
          '&:hover, &:active': { backgroundColor: (theme.vars ?? theme).palette.action.hover },
        },
      }),
    },
  },
  MuiSkeleton: {
    styleOverrides: {
      root: {
        '@media (prefers-reduced-motion: reduce)': {
          animation: 'none',
          '&::after': { animation: 'none' },
        },
      },
    },
  },
  MuiDialog: {
    styleOverrides: {
      root: ({ theme }) => ({
        '& .MuiDialog-paper': {
          borderRadius: '10px',
          border: '1px solid',
          borderColor: (theme.vars || theme).palette.divider,
        },
      }),
    },
  },
  MuiLinearProgress: {
    styleOverrides: {
      root: ({ theme }) => ({
        height: 8,
        borderRadius: 8,
        backgroundColor: gray[200],
        ...theme.applyStyles('dark', {
          backgroundColor: gray[800],
        }),
      }),
    },
  },
};
