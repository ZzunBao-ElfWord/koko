import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  deleteStoreProject,
  errText,
  fetchSpacesLite,
  fetchStoreProjects,
  saveStoreProject,
  type InviteCategory,
  type StoreProjectRow,
} from '../api/client';
import { Badge, Button, Card, EmptyState, Input, Modal, PageHeader, Textarea } from '../components/ui/primitives';
import { SpacePicker } from '../components/ui/SpacePicker';
import ConfirmDialog from '../components/ui/ConfirmDialog';
import { Field, useIsSuper } from './chain/chain-shared';

const CATEGORY_OPTIONS: { value: InviteCategory; label: string; tone: 'amber' | 'gray' | 'indigo' }[] = [
  { value: 'official', label: '官方产品', tone: 'amber' },
  { value: 'community', label: '社区产品', tone: 'gray' },
  { value: 'anchor', label: '主播产品', tone: 'indigo' },
];

const EMPTY_FORM = {
  server_id: '',
  name: '',
  description: '',
  cover_url: '',
  category: 'community' as InviteCategory,
  listed: true,
  sort: '0',
};

// 商店项目 = 一个空间靓号项目。
// 项目下的靓号由「邀请码配置」创建，按空投 / 售卖陈列在 App 商店；分类、封面、介绍、上架在此按空间统一配置。
export default function StoreProjects() {
  const isSuper = useIsSuper();
  const qc = useQueryClient();
  const [q, setQ] = useState('');
  const [editing, setEditing] = useState<StoreProjectRow | null>(null);
  const [creating, setCreating] = useState(false);
  const [form, setForm] = useState({ ...EMPTY_FORM });
  const [formError, setFormError] = useState('');
  const [pendingDelete, setPendingDelete] = useState<StoreProjectRow | null>(null);

  const listQuery = useQuery({ queryKey: ['store-projects'], queryFn: fetchStoreProjects });
  const spacesQuery = useQuery({ queryKey: ['invite-spaces'], queryFn: fetchSpacesLite, enabled: isSuper });

  const rows = useMemo(() => {
    const all = listQuery.data ?? [];
    const kw = q.trim().toLowerCase();
    if (!kw) return all;
    return all.filter(
      (r) =>
        (r.name || '').toLowerCase().includes(kw) ||
        (r.server_name || '').toLowerCase().includes(kw) ||
        (r.server_id || '').toLowerCase().includes(kw),
    );
  }, [listQuery.data, q]);

  const openCreate = () => {
    setForm({ ...EMPTY_FORM });
    setFormError('');
    setCreating(true);
    setEditing(null);
  };

  const openEdit = (row: StoreProjectRow) => {
    setForm({
      server_id: row.server_id,
      name: row.name || row.server_name || '',
      description: row.description || '',
      cover_url: row.cover_url || '',
      category: (row.category as InviteCategory) || 'community',
      listed: row.listed,
      sort: String(row.sort ?? 0),
    });
    setFormError('');
    setEditing(row);
    setCreating(false);
  };

  const close = () => {
    setCreating(false);
    setEditing(null);
    setFormError('');
  };

  const save = useMutation({
    mutationFn: () =>
      saveStoreProject(form.server_id, {
        name: form.name.trim(),
        description: form.description.trim(),
        cover_url: form.cover_url.trim(),
        category: form.category,
        listed: form.listed,
        sort: Number(form.sort) || 0,
      }),
    onSuccess: () => {
      close();
      setForm({ ...EMPTY_FORM });
      void qc.invalidateQueries({ queryKey: ['store-projects'] });
    },
    onError: (e) => setFormError(errText(e, '保存项目失败')),
  });

  const remove = useMutation({
    mutationFn: () => deleteStoreProject(pendingDelete!.server_id),
    onSuccess: () => {
      setPendingDelete(null);
      void qc.invalidateQueries({ queryKey: ['store-projects'] });
    },
  });

  const open = creating || !!editing;
  const spaces = spacesQuery.data ?? [];

  return (
    <div>
      <PageHeader
        title="商店项目"
        desc="一个空间就是一档靓号项目：项目下挂该空间创建的全部靓号，按「空投 / 售卖」陈列在 App 商店。分类、封面、介绍、上架在这里按空间统一配置。"
      />

      <div className="mb-4 flex flex-wrap items-center gap-2">
        <Input
          value={q}
          onChange={(e) => setQ(e.target.value)}
          placeholder="搜索项目名 / 空间名 / 空间 ID"
          className="w-72"
        />
        <Button onClick={() => void listQuery.refetch()} disabled={listQuery.isFetching}>
          刷新
        </Button>
        {isSuper ? (
          <Button variant="primary" className="ml-auto" onClick={openCreate}>
            + 添加项目
          </Button>
        ) : null}
      </div>

      {listQuery.error ? <div className="mb-3 text-sm text-red-600">{errText(listQuery.error, '项目列表加载失败')}</div> : null}

      <Card>
        {!rows.length ? (
          <EmptyState text={isSuper ? '还没有项目：点右上角「添加项目」，选一个空间即可' : '暂无项目'} />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-sm">
              <thead>
                <tr className="border-b border-gray-200 text-xs text-gray-500">
                  <th className="px-2 py-2 font-medium">项目</th>
                  <th className="px-2 py-2 font-medium">分类</th>
                  <th className="px-2 py-2 font-medium">靓号</th>
                  <th className="px-2 py-2 font-medium">领取</th>
                  <th className="px-2 py-2 font-medium">上架</th>
                  <th className="px-2 py-2 font-medium">排序</th>
                  <th className="px-2 py-2 font-medium">操作</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((row) => {
                  const tone = CATEGORY_OPTIONS.find((o) => o.value === row.category)?.tone ?? 'gray';
                  const label = CATEGORY_OPTIONS.find((o) => o.value === row.category)?.label ?? '社区产品';
                  return (
                    <tr key={row.server_id} className="border-b border-gray-100 last:border-0">
                      <td className="px-2 py-2">
                        <div className="font-medium text-gray-900">{row.name || row.server_name || '未命名项目'}</div>
                        <div className="font-mono text-xs text-gray-400">{row.server_id}</div>
                        {!row.configured ? (
                          <span className="text-xs text-gray-400">未配置（按空间自动推断）</span>
                        ) : null}
                      </td>
                      <td className="px-2 py-2">
                        <Badge tone={tone}>{label}</Badge>
                      </td>
                      <td className="px-2 py-2 text-xs text-gray-600">
                        共 {row.item_count} · 在售 {row.sale_count} · 空投 {row.airdrop_count}
                        {row.available_count ? <span className="ml-1 text-emerald-600">可买 {row.available_count}</span> : null}
                      </td>
                      <td className="px-2 py-2 text-xs text-gray-600">{row.total_used}</td>
                      <td className="px-2 py-2">
                        <Badge tone={row.listed ? 'green' : 'gray'}>{row.listed ? '已上架' : '已下架'}</Badge>
                      </td>
                      <td className="px-2 py-2 text-xs text-gray-600">{row.sort}</td>
                      <td className="px-2 py-2">
                        {isSuper ? (
                          <div className="flex flex-wrap items-center gap-2">
                            <Button variant="ghost" onClick={() => openEdit(row)}>
                              编辑
                            </Button>
                            {row.configured ? (
                              <Button variant="ghost" onClick={() => setPendingDelete(row)}>
                                删除配置
                              </Button>
                            ) : null}
                          </div>
                        ) : (
                          <span className="text-xs text-gray-400">只读</span>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      <Modal
        open={open}
        title={editing ? `编辑项目 · ${editing.name || editing.server_name}` : '添加商店项目'}
        onClose={close}
        width="max-w-2xl"
      >
        <div className="grid gap-3 md:grid-cols-2">
          <div className="block md:col-span-2">
            <span className="mb-1 block text-xs font-medium text-gray-500">空间（一个空间一个项目，创建后不可更换）</span>
            {editing ? (
              <Input value={`${editing.server_name || editing.name}（${editing.server_id}）`} disabled />
            ) : (
              <SpacePicker
                spaces={spaces}
                value={form.server_id}
                loading={spacesQuery.isLoading}
                onChange={(id) => {
                  const s = spaces.find((x) => x.id === id);
                  setForm((f) => ({ ...f, server_id: id, name: f.name || s?.name || '' }));
                }}
              />
            )}
          </div>
          <Field label="项目名称（默认取空间名，可改）">
            <Input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="如：空空官方首发企划" />
          </Field>
          <Field label="分类（决定商店板块）">
            <select
              className="input"
              value={form.category}
              onChange={(e) => setForm({ ...form, category: e.target.value as InviteCategory })}
            >
              {CATEGORY_OPTIONS.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </select>
          </Field>
          <Field label="封面图地址（留空则取项目内靓号封面）">
            <Input value={form.cover_url} onChange={(e) => setForm({ ...form, cover_url: e.target.value })} placeholder="https://…" />
          </Field>
          <Field label="排序权重（越大越靠前）">
            <Input type="number" value={form.sort} onChange={(e) => setForm({ ...form, sort: e.target.value })} />
          </Field>
          <div className="md:col-span-2">
            <Field label="项目介绍（选填，展示在项目详情）">
              <Textarea
                rows={3}
                value={form.description}
                onChange={(e) => setForm({ ...form, description: e.target.value })}
                placeholder="例如：本空间首批靓号，含空投给主播的纪念号与限量售卖号"
              />
            </Field>
          </div>
          <label className="flex items-center gap-2 text-sm text-gray-700">
            <input
              type="checkbox"
              checked={form.listed}
              onChange={(e) => setForm({ ...form, listed: e.target.checked })}
            />
            在商店上架
          </label>
        </div>
        {formError ? <div className="mt-3 text-sm text-red-600">{formError}</div> : null}
        <div className="mt-4 flex items-center gap-3">
          <Button
            variant="primary"
            disabled={save.isPending || !form.server_id || !form.name.trim()}
            onClick={() => save.mutate()}
          >
            {save.isPending ? '保存中…' : '保存'}
          </Button>
          <Button onClick={close}>取消</Button>
          <span className="text-xs text-gray-400">项目下的靓号在「邀请码配置」里创建，选「空投」或「售卖」</span>
        </div>
      </Modal>

      <ConfirmDialog
        open={!!pendingDelete}
        title="删除项目配置？"
        description={`将清除「${pendingDelete?.name ?? ''}」的商店配置，项目会回落到按空间自动推断。空间与项目内的靓号不受影响。`}
        confirmText="删除配置"
        loading={remove.isPending}
        onCancel={() => setPendingDelete(null)}
        onConfirm={() => remove.mutate()}
      />
    </div>
  );
}
