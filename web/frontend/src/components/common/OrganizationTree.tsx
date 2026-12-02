import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import AccountTreeOutlined from '@mui/icons-material/AccountTreeOutlined';
import BusinessOutlined from '@mui/icons-material/BusinessOutlined';
import GroupsOutlined from '@mui/icons-material/GroupsOutlined';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { SimpleTreeView } from '@mui/x-tree-view/SimpleTreeView';
import { TreeItem, treeItemClasses } from '@mui/x-tree-view/TreeItem';
import { useTranslation } from 'react-i18next';
import { get } from '../../api/client';
import { EMPTY_ID, type DirectoryNode, type DirectoryPage } from '../../api/management';
import { Failure } from './Feedback';

interface Branch {
  nodes: DirectoryNode[];
  loading: boolean;
  next?: string;
  error?: unknown;
  retry?: string;
}

const emptyPaths: DirectoryNode[][] = [];

export default function OrganizationTree({ root = EMPTY_ID, paths = emptyPaths, selected, onSelect, describe, system = false, includeArchived = false }: {
  root?: string;
  paths?: DirectoryNode[][];
  selected?: string;
  onSelect: (id: string, name: string, hasChildren: boolean) => void;
  describe?: (node: DirectoryNode) => ReactNode;
  system?: boolean;
  includeArchived?: boolean;
}) {
  const { t } = useTranslation(['management', 'common']);
  const [branches, setBranches] = useState<Record<string, Branch>>({});
  const [overrides, setOverrides] = useState<Record<string, boolean>>({});
  const active = useRef(new Map<string, AbortController>());
  const defaultExpanded = paths.flatMap((path) => path.slice(0, -1).map((node) => node.id));
  const expanded = [...new Set([...defaultExpanded, ...Object.keys(overrides)])].filter((id) => overrides[id] ?? true);
  const openBranches = [root, ...expanded].join(',');
  const select = (id: string) => {
    const node = paths.flat().find((item) => item.id === id) ??
      Object.values(branches).flatMap((branch) => branch.nodes).find((item) => item.id === id);
    if (node) onSelect(id, node.name, node.has_children);
  };

  useEffect(() => {
    const requests = active.current;
    return () => { requests.forEach((controller) => controller.abort()); requests.clear(); };
  }, []);

  const load = useCallback((id: string, cursor = '') => {
    if (active.current.has(id)) return;
    const controller = new AbortController();
    active.current.set(id, controller);
    const params = new URLSearchParams({ parent_id: id, ...(cursor && { cursor }), ...(includeArchived && { include_archived: 'true' }) });
    setBranches((current) => ({ ...current, [id]: { ...current[id], nodes: current[id]?.nodes ?? [], loading: true, error: undefined } }));
    void get<DirectoryPage>('/management/' + (system ? 'system-organizations' : 'directory') + '/children?' + params, controller.signal).then(
      (page) => {
        if (controller.signal.aborted) return;
        setBranches((current) => ({
          ...current,
          [id]: { nodes: cursor ? [...current[id].nodes, ...page.data] : page.data, loading: false, next: page.next_cursor },
        }));
      },
      (error: unknown) => {
        if (controller.signal.aborted) return;
        setBranches((current) => ({ ...current, [id]: { ...current[id], loading: false, error, retry: cursor } }));
      },
    ).finally(() => { if (active.current.get(id) === controller) active.current.delete(id); });
  }, [includeArchived, system]);

  useEffect(() => {
    for (const id of openBranches.split(',')) {
      const branch = branches[id];
      if (!branch || (branch.loading && !active.current.has(id))) load(id);
    }
  }, [openBranches, branches, load]);

  function renderBranch(parent: string) {
    const branch = branches[parent];
    const nodes = new Map(paths.flat().filter((node) => node.parent_id === parent).map((node) => [node.id, node]));
    branch?.nodes.forEach((node) => nodes.set(node.id, node));
    const sorted = [...nodes.values()].sort((a, b) => a.name.localeCompare(b.name, 'zh-CN'));
    return (
      <>
        {sorted.map((node) => (
          <TreeItem key={node.id} itemId={node.id} label={
            <Stack direction="row" spacing={0.75} sx={{ minWidth: 0, alignItems: 'flex-start' }}>
              {node.kind === 'base' ? <BusinessOutlined fontSize="small" color="action" />
                : node.kind === 'group' ? <GroupsOutlined fontSize="small" color="action" />
                  : <AccountTreeOutlined fontSize="small" color="action" />}
              <Stack spacing={0.25} sx={{ minWidth: 0, overflowWrap: 'anywhere' }}>
                <Typography variant="body2">{node.name}</Typography>
                {describe?.(node)}
              </Stack>
            </Stack>
          }>
            {node.has_children && renderBranch(node.id)}
          </TreeItem>
        ))}
        {(!branch || branch.loading) && <TreeItem itemId={'loading:' + parent} label={t('common:feedback.loading')} disabled />}
        {branch?.error !== undefined && parent !== root && <TreeItem itemId={'retry:' + parent} label={t('common:actions.retry')} />}
        {branch?.next && !branch.error && !branch.loading && <TreeItem itemId={'more:' + parent} label={t('workspace.loadMore')} />}
      </>
    );
  }

  return (
    <Stack spacing={1} sx={{ minWidth: 0 }}>
      {branches[root]?.error !== undefined && <Failure error={branches[root].error} retry={() => load(root, branches[root].retry)} />}
      {branches[root] && !branches[root].loading && !branches[root].nodes.length && !branches[root].error
        ? <Typography color="text.secondary">{t('workspace.noChildren')}</Typography>
        : <SimpleTreeView aria-label={t('workspace.tree')} expansionTrigger="content"
          expandedItems={expanded} selectedItems={selected ?? null}
          sx={{
            minWidth: 0,
            [`& .${treeItemClasses.content}`]: { py: 0.75, gap: 0.75, minHeight: 34 },
            [`& .${treeItemClasses.groupTransition}`]: { borderInlineStart: '1px solid', borderColor: 'divider', ml: 1, pl: 0.5 },
          }}
          onItemExpansionToggle={(_, id, open) => setOverrides((current) => ({ ...current, [id]: open }))}
          onSelectedItemsChange={(_, id) => {
            if (!id) return;
            const [action, parent] = id.split(':');
            if (action === 'more') load(parent, branches[parent]?.next);
            else if (action === 'retry') load(parent, branches[parent]?.retry);
            else select(id);
          }}>
          {renderBranch(root)}
        </SimpleTreeView>}
    </Stack>
  );
}
