import type { ReactElement } from 'react';
import Box from '@mui/material/Box';
import {
  DataGrid, GridActionsCell, GridActionsCellItem, type DataGridProps, type GridColDef, type GridValidRowModel,
} from '@mui/x-data-grid';
import { zhCN } from '@mui/x-data-grid/locales';
import { useTranslation } from 'react-i18next';
import { pageMeta } from '../../config/pageMeta';
import { resolveLocale, type Locale } from '../../i18n/locales';

const initialState = { pagination: { paginationModel: { pageSize: 10 } } };
const pageSizes = [5, 10, 25];
const gridLocales = {
  'zh-CN': zhCN.components.MuiDataGrid.defaultProps.localeText,
} satisfies Record<Locale, DataGridProps['localeText']>;

interface RecordAction {
  id: string;
  icon: ReactElement;
  label: string;
  onClick: () => void;
}

export function recordActions<R extends GridValidRowModel>(
  headerName: string,
  getActions: (row: R) => RecordAction[],
  field = 'actions',
): GridColDef<R> {
  return {
    field,
    type: 'actions',
    headerName,
    renderCell: (params) => {
      const actions = getActions(params.row);
      const showInMenu = actions.length > 2;
      return (
        <GridActionsCell {...params}>
          {actions.map(({ id, ...action }) => (
            <GridActionsCellItem key={id} {...action}
              {...(showInMenu ? { showInMenu: true } : { title: action.label })} />
          ))}
        </GridActionsCell>
      );
    },
  };
}

export default function RecordsGrid<R extends GridValidRowModel>(props: DataGridProps<R>) {
  const { i18n } = useTranslation();
  const locale = resolveLocale(i18n.resolvedLanguage);

  return (
    <Box sx={{
      display: 'flex',
      flexDirection: 'column',
      minWidth: 0,
      minHeight: 220,
      maxHeight: 'clamp(280px, 55dvh, 480px)',
    }}>
      <DataGrid<R>
        nonce={pageMeta('csp-nonce') || undefined}
        disableEval
        disableRowSelectionOnClick
        initialState={initialState}
        showToolbar
        pageSizeOptions={pageSizes}
        localeText={gridLocales[locale]}
        slotProps={{
          loadingOverlay: { variant: 'circular-progress', noRowsVariant: 'circular-progress' },
          baseIconButton: { size: 'small' },
        }}
        {...props}
      />
    </Box>
  );
}
