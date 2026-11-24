import { DataGrid, type DataGridProps, type GridValidRowModel } from '@mui/x-data-grid';
import { zhCN } from '@mui/x-data-grid/locales';
import { useTranslation } from 'react-i18next';
import { pageMeta } from '../../config/pageMeta';
import { resolveLocale, type Locale } from '../../i18n/locales';

const initialState = { pagination: { paginationModel: { pageSize: 10 } } };
const pageSizes = [5, 10, 25];
const gridLocales = {
  'zh-CN': zhCN.components.MuiDataGrid.defaultProps.localeText,
} satisfies Record<Locale, DataGridProps['localeText']>;

export default function RecordsGrid<R extends GridValidRowModel>(props: DataGridProps<R>) {
  const { i18n } = useTranslation();
  const locale = resolveLocale(i18n.resolvedLanguage);

  return (
    <DataGrid<R>
      autoHeight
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
  );
}
