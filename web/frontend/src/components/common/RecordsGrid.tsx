import type { ReactElement, ReactNode } from 'react';
import Box from '@mui/material/Box';
import Stack from '@mui/material/Stack';
import {
  DataGrid, GridActionsCell, GridActionsCellItem, gridClasses, type DataGridProps, type GridColDef, type GridValidRowModel,
} from '@mui/x-data-grid';
import { zhCN } from '@mui/x-data-grid/locales';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router';
import { pageMeta } from '../../config/pageMeta';
import { resolveLocale, type Locale } from '../../i18n/locales';
import { Failure } from './Feedback';

const initialState = { pagination: { paginationModel: { pageSize: 10 } } };
const pageSizes = [5, 10, 25];
const gridLocales = {
  'zh-CN': zhCN.components.MuiDataGrid.defaultProps.localeText,
} satisfies Record<Locale, DataGridProps['localeText']>;

export interface RecordAction {
  id: string;
  icon: ReactElement;
  label: string;
  onClick: () => void;
  color?: 'error' | 'warning';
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
          {actions.map(({ id, icon, label, onClick }) => (
            <GridActionsCellItem key={id} icon={icon} label={label} onClick={onClick}
              {...(showInMenu ? { showInMenu: true } : { title: label })} />
          ))}
        </GridActionsCell>
      );
    },
  };
}

export default function RecordsGrid<R extends GridValidRowModel>({ rowPath, onRefresh, actions, error, ...props }: DataGridProps<R> & {
  rowPath?: (row: R) => string | undefined;
  onRefresh: () => void;
  actions?: ReactNode;
  error?: unknown;
}) {
  const { i18n } = useTranslation();
  const navigate = useNavigate();
  const locale = resolveLocale(i18n.resolvedLanguage);

  function openRow(row: R) {
    const path = rowPath?.(row);
    if (path) void navigate(path);
  }

  return (
    <Stack spacing={1.5} sx={{ minWidth: 0 }}>
      {actions && <Stack direction="row" useFlexGap sx={{ alignItems: 'center', justifyContent: 'flex-end', flexWrap: 'wrap', gap: 1 }}>
        {actions}
      </Stack>}
      {error !== undefined ? <Failure error={error} retry={onRefresh} /> : (
        <Box sx={{
          display: 'flex',
          flexDirection: 'column',
          minWidth: 0,
          minHeight: 220,
          maxHeight: 'clamp(280px, 55dvh, 480px)',
          [`& .${gridClasses.row}.record-link`]: { cursor: 'pointer' },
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
              loadingOverlay: { variant: 'skeleton', noRowsVariant: 'skeleton' },
              baseIconButton: { size: 'small' },
            }}
            {...props}
            {...(rowPath && {
              getRowClassName: (params) => [props.getRowClassName?.(params), rowPath(params.row) && 'record-link'].filter(Boolean).join(' '),
              onRowClick: (params, event) => {
                if (event.target instanceof Element && !event.target.closest('button, a, input, [role="button"], [role="combobox"]')) {
                  openRow(params.row);
                }
              },
              onCellKeyDown: (params, event) => {
                if (event.key === 'Enter' && !event.repeat && event.target === event.currentTarget && params.colDef.type !== 'actions' && rowPath(params.row)) {
                  event.defaultMuiPrevented = true;
                  openRow(params.row);
                }
              },
            })}
          />
        </Box>
      )}
    </Stack>
  );
}
