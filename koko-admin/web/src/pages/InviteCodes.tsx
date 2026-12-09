import { useEffect, useState, type ChangeEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  createInviteCode,
  errText,
  fetchAuthOptions,
  fetchInviteCodes,
  fetchSpacesLite,
  revokeInviteCode,
  syncInviteCodeOwner,
  syncInviteCodePause,
  updateInviteCode,
  type InviteAllocation,
  type InviteCodeRow,
} from '../api/client';
import { Badge, Button, Card, EmptyState, Input, Modal, PageHeader } from '../components/ui/primitives';
import { SpacePicker } from '../components/ui/SpacePicker';
import ConfirmDialog from '../components/ui/ConfirmDialog';
import { Field, useIsSuper } from './chain/chain-shared';

const STATUS_LABEL: Record<string, string> = {
  active: '使用中',
  used: '已用完',
  revoked: '已撤销',
  expired: '已过期',
};

const fmtTime = (ms: number) => (ms > 0 ? new Date(ms).toLocaleString('zh-CN') : '永久有效');
const toLocalInput = (ms: number) => {
  if (!ms) return '';
  const d = new Date(ms - new Date().getTimezoneOffset() * 60_000);
  return d.toISOString().slice(0, 16);
};

interface AuthOption {
  authId: string;
  ipOwner: string;
  contractNo: string;
  valid: boolean;
}

// 新建表单默认值：能默认的全部默认 —— 邀请码永久有效、次数不限、首个有效授权、
// 授权对应的链上地址、空间沿用上次选择、主播名/标题按空间名自动生成。
const LAST_SERVER_KEY = 'koko_admin_invite_last_server';

const EMPTY_CREATE_FORM = {
  code: '',
  server_id: '',
  auth_id: '',
  chain_address: '',
  partner_name: '',
  title: '',
  cover_url: '',
  max_uses: '0',
  expires_mode: 'forever',
  expires_local: '',
  // 获取方式：默认空投给主播；需要上架商店售卖的切「售卖」。
  allocation: 'airdrop' as InviteAllocation,
  price_yuan: '',
};

// 未手填标题时，按「主播名 / 空间名 + 专属空间邀请函」自动生成。
const autoTitle = (partnerName: string, serverName: string) => {
  const name = (partnerName || serverName || '').trim();
  return name ? `${name}专属空间邀请函` : '空空邀请函';
};

// 数字邀请码配置：运营为主播空间定向配置纯数字码，系统复用现有授权铸造内部凭证。
// 页面文案不出现 NFT / 数字藏品 / 区块链字样；链上字段仅 super_admin 可见。
export default function InviteCodes() {
  const isSuper = useIsSuper();
  const qc = useQueryClient();

  const [q, setQ] = useState('');
  const [status, setStatus] = useState('');
  const [page, setPage] = useState(1);
  const listQuery = useQuery({
    queryKey: ['invite-codes', q, status, page],
    queryFn: () => fetchInviteCodes(q, status, page),
    refetchOnWindowFocus: false,
  });

  // 下拉数据
  const spacesQuery = useQuery({ queryKey: ['invite-spaces'], queryFn: fetchSpacesLite, enabled: isSuper });
  const authQuery = useQuery({ queryKey: ['invite-auth-options'], queryFn: fetchAuthOptions, enabled: isSuper });

  // 新建表单
  const [createOpen, setCreateOpen] = useState(false);
  const [form, setForm] = useState({ ...EMPTY_CREATE_FORM });
  const [formError, setFormError] = useState('');
  const [titleTouched, setTitleTouched] = useState(false);
  const openCreate = () => {
    let lastServer = '';
    try {
      lastServer = localStorage.getItem(LAST_SERVER_KEY) ?? '';
    } catch {
      // 隐私模式 / 禁用存储时忽略，退化为手动选择空间
    }
    const firstAuth = (authQuery.data ?? []).find((a) => a.valid);
    const lastName = (spacesQuery.data ?? []).find((s) => s.id === lastServer)?.name ?? '';
    setForm({
      ...EMPTY_CREATE_FORM,
      server_id: lastServer,
      auth_id: firstAuth?.authId ?? '',
      chain_address: firstAuth?.ipOwner ?? '',
      partner_name: lastName,
      title: autoTitle(lastName, lastName),
    });
    setTitleTouched(false);
    setFormError('');
    setCreateOpen(true);
  };

  // 下拉数据是异步的：弹窗打开时若授权还没回来，就绪后自动补默认（不覆盖用户已选）。
  useEffect(() => {
    if (!createOpen) return;
    const firstAuth = (authQuery.data ?? []).find((a) => a.valid);
    if (!firstAuth) return;
    setForm((f) => (f.auth_id ? f : { ...f, auth_id: firstAuth.authId, chain_address: f.chain_address || firstAuth.ipOwner }));
  }, [createOpen, authQuery.data]);

  // 空间列表延迟到达时，补齐「上次选择的空间」对应的默认主播名 / 标题。
  useEffect(() => {
    if (!createOpen || !form.server_id) return;
    const name = (spacesQuery.data ?? []).find((s) => s.id === form.server_id)?.name ?? '';
    if (!name) return;
    setForm((f) => (f.partner_name ? f : { ...f, partner_name: name, title: titleTouched ? f.title : autoTitle(name, name) }));
  }, [createOpen, spacesQuery.data, form.server_id, titleTouched]);

  const set = (k: keyof typeof form) => (e: ChangeEvent<HTMLInputElement | HTMLSelectElement>) => {
    if (k === 'title') setTitleTouched(true);
    setForm({ ...form, [k]: e.target.value });
  };
  const onAuthChange = (e: ChangeEvent<HTMLSelectElement>) => {
    const opt = (authQuery.data ?? []).find((a) => a.authId === e.target.value);
    setForm({ ...form, auth_id: e.target.value, chain_address: opt?.ipOwner ?? '' });
  };
  const onSpaceChange = (id: string) => {
    const name = (spacesQuery.data ?? []).find((s) => s.id === id)?.name ?? '';
    setForm((f) => ({
      ...f,
      server_id: id,
      partner_name: f.partner_name || name,
      title: titleTouched ? f.title : autoTitle(f.partner_name || name, name),
    }));
  };
  const onPartnerNameChange = (e: ChangeEvent<HTMLInputElement>) => {
    const v = e.target.value;
    const name = (spacesQuery.data ?? []).find((s) => s.id === form.server_id)?.name ?? '';
    setForm((f) => ({ ...f, partner_name: v, title: titleTouched ? f.title : autoTitle(v, name) }));
  };

  const invalidCode = form.code !== '' && !/^[1-9]\d{2,9}$/.test(form.code);
  const create = useMutation({
    mutationFn: () =>
      createInviteCode({
        code: form.code,
        server_id: form.server_id,
        auth_id: form.auth_id,
        chain_address: form.chain_address,
        partner_name: form.partner_name || undefined,
        title: form.title || undefined,
        cover_url: form.cover_url || undefined,
        max_uses: Number(form.max_uses) || 0,
        // 默认永久有效：不传 expires_at_ms，服务端零值 0 即永不过期。
        expires_at_ms:
          form.expires_mode === 'custom' && form.expires_local
            ? new Date(form.expires_local).getTime()
            : undefined,
        allocation: form.allocation,
        price_cents: form.allocation === 'sale' ? Math.round(Number(form.price_yuan || '0') * 100) : 0,
      }),
    onSuccess: () => {
      try {
        localStorage.setItem(LAST_SERVER_KEY, form.server_id);
      } catch {
        // 存储不可用时忽略，不影响本次创建
      }
      setCreateOpen(false);
      setForm({ ...EMPTY_CREATE_FORM });
      setTitleTouched(false);
      setFormError('');
      void qc.invalidateQueries({ queryKey: ['invite-codes'] });
    },
    onError: (e) => setFormError(errText(e, '配置失败')),
  });

  // 编辑
  const [editing, setEditing] = useState<InviteCodeRow | null>(null);
  const [editForm, setEditForm] = useState({
    title: '',
    cover_url: '',
    partner_name: '',
    max_uses: '0',
    expires_local: '',
    allocation: 'airdrop' as InviteAllocation,
    price_yuan: '',
  });
  const openEdit = (row: InviteCodeRow) => {
    setEditing(row);
    setEditForm({
      title: row.title,
      cover_url: row.cover_url,
      partner_name: row.partner_name,
      max_uses: String(row.max_uses),
      expires_local: toLocalInput(row.expires_at_ms),
      allocation: row.allocation ?? 'airdrop',
      price_yuan: row.price_cents ? String(row.price_cents / 100) : '',
    });
  };
  const edit = useMutation({
    mutationFn: () =>
      updateInviteCode(editing!.code, {
        title: editForm.title,
        cover_url: editForm.cover_url,
        partner_name: editForm.partner_name,
        max_uses: Number(editForm.max_uses) || 0,
        expires_at_ms: editForm.expires_local ? new Date(editForm.expires_local).getTime() : 0,
        allocation: editForm.allocation,
        price_cents: editForm.allocation === 'sale' ? Math.round(Number(editForm.price_yuan || '0') * 100) : 0,
      }),
    onSuccess: () => {
      setEditing(null);
      void qc.invalidateQueries({ queryKey: ['invite-codes'] });
    },
  });

  // 撤销
  const [pendingRevoke, setPendingRevoke] = useState<InviteCodeRow | null>(null);
  const revoke = useMutation({
    mutationFn: () => revokeInviteCode(pendingRevoke!.code),
    onSuccess: () => {
      setPendingRevoke(null);
      void qc.invalidateQueries({ queryKey: ['invite-codes'] });
    },
  });

  // 转赠开关：开启前需确认，链上同步失败时提示且不落库
  const [actionError, setActionError] = useState('');
  const [pendingTransfer, setPendingTransfer] = useState<{ code: string; enabled: boolean } | null>(null);
  const toggleTransfer = useMutation({
    mutationFn: ({ code, enabled }: { code: string; enabled: boolean }) => updateInviteCode(code, { transfer_enabled: enabled }),
    onSuccess: () => {
      setPendingTransfer(null);
      setActionError('');
      void qc.invalidateQueries({ queryKey: ['invite-codes'] });
    },
    onError: (e) => {
      setPendingTransfer(null);
      setActionError(errText(e, '设置转赠开关失败'));
    },
  });

  // 从链上拉取最新持有人写回业务库
  const syncOwner = useMutation({
    mutationFn: (code: string) => syncInviteCodeOwner(code),
    onSuccess: () => {
      setActionError('');
      void qc.invalidateQueries({ queryKey: ['invite-codes'] });
    },
    onError: (e) => setActionError(errText(e, '同步持有人失败')),
  });

  // 链上冻结状态待同步时手动重试
  const syncPause = useMutation({
    mutationFn: (code: string) => syncInviteCodePause(code),
    onSuccess: () => {
      setActionError('');
      void qc.invalidateQueries({ queryKey: ['invite-codes'] });
    },
    onError: (e) => setActionError(errText(e, '同步凭证状态失败')),
  });

  const rows = listQuery.data?.items ?? [];
  const authOpts: AuthOption[] = (authQuery.data ?? []).filter((a) => a.valid);

  return (
    <div>
      <PageHeader title="邀请码配置" desc="为主播空间配置专属数字邀请码；系统将自动生成对应的邀请凭证（转赠默认关闭，状态异常时点「同步凭证」重试）" />

      <div className="mb-4 flex flex-wrap items-center gap-2">
        <Input value={q} onChange={(e) => { setQ(e.target.value); setPage(1); }} placeholder="搜索邀请码" className="w-48" />
        <select className="input w-36" value={status} onChange={(e) => { setStatus(e.target.value); setPage(1); }}>
          <option value="">全部状态</option>
          <option value="active">使用中</option>
          <option value="used">已用完</option>
          <option value="revoked">已撤销</option>
          <option value="expired">已过期</option>
        </select>
        <Button onClick={() => void listQuery.refetch()} disabled={listQuery.isFetching}>刷新</Button>
        {isSuper ? (
          <Button variant="primary" className="ml-auto" onClick={openCreate}>+ 新建邀请码</Button>
        ) : null}
      </div>

      {listQuery.error ? <div className="mb-3 text-sm text-red-600">{errText(listQuery.error, '列表加载失败')}</div> : null}
      {actionError ? <div className="mb-3 text-sm text-red-600">{actionError}</div> : null}

      <Card>
        {!rows.length ? (
          <EmptyState text="暂无邀请码" />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-sm">
              <thead>
                <tr className="border-b border-gray-200 text-xs text-gray-500">
                  <th className="px-2 py-2 font-medium">邀请码</th>
                  <th className="px-2 py-2 font-medium">空间</th>
                  <th className="px-2 py-2 font-medium">专属主播</th>
                  <th className="px-2 py-2 font-medium">获取方式</th>
                  <th className="px-2 py-2 font-medium">状态</th>
                  <th className="px-2 py-2 font-medium">使用</th>
                  <th className="px-2 py-2 font-medium">有效期</th>
                  <th className="px-2 py-2 font-medium">操作</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((row) => (
                  <tr key={row.id} className="border-b border-gray-100 last:border-0">
                    <td className="px-2 py-2 font-mono text-base font-semibold tracking-wider">{row.code}</td>
                    <td className="px-2 py-2">{row.server_name || row.server_id}</td>
                    <td className="px-2 py-2">{row.partner_name || '-'}</td>
                    <td className="px-2 py-2">
                      <div className="flex flex-wrap items-center gap-1">
                        <Badge tone={row.allocation === 'sale' ? 'amber' : 'gray'}>
                          {row.allocation === 'sale' ? (row.sold ? '已售出' : '售卖') : '空投'}
                        </Badge>
                        {row.allocation === 'sale' && row.price_cents ? (
                          <span className="text-xs text-gray-500">¥{(row.price_cents / 100).toFixed(2)}</span>
                        ) : null}
                      </div>
                    </td>
                    <td className="px-2 py-2">
                      <Badge tone={row.status === 'active' ? 'green' : row.status === 'revoked' ? 'red' : 'gray'}>
                        {STATUS_LABEL[row.status] ?? row.status}
                      </Badge>
                    </td>
                    <td className="px-2 py-2">{row.used_count}{row.max_uses > 0 ? ` / ${row.max_uses}` : ''}</td>
                    <td className="px-2 py-2 text-xs text-gray-500">{fmtTime(row.expires_at_ms)}</td>
                    <td className="px-2 py-2">
                      <div className="flex flex-wrap items-center gap-2">
                        {isSuper ? (
                          <>
                            <Button variant="ghost" onClick={() => openEdit(row)}>编辑</Button>
                            {row.status === 'active' ? (
                              <Button variant="ghost" onClick={() => setPendingRevoke(row)}>撤销</Button>
                            ) : null}
                            {row.chain_ready ? (
                              <Button
                                variant="ghost"
                                title={row.owner_address ? `当前持有人：${row.owner_address}` : undefined}
                                disabled={syncOwner.isPending}
                                onClick={() => syncOwner.mutate(row.code)}
                              >
                                同步持有人
                              </Button>
                            ) : null}
                            {row.chain_ready && row.pause_pending ? (
                              <Button variant="ghost" disabled={syncPause.isPending} onClick={() => syncPause.mutate(row.code)}>同步凭证</Button>
                            ) : null}
                            {row.chain_ready && !row.pause_pending ? (
                              <label
                                className="flex items-center gap-1 text-xs text-gray-600"
                                title={row.status !== 'active' && !row.transfer_enabled ? '仅使用中的邀请码可开启转赠' : undefined}
                              >
                                <input
                                  type="checkbox"
                                  checked={row.transfer_enabled}
                                  disabled={toggleTransfer.isPending || (row.status !== 'active' && !row.transfer_enabled)}
                                  onChange={(e) => {
                                    setActionError('');
                                    setPendingTransfer({ code: row.code, enabled: e.target.checked });
                                  }}
                                />
                                允许转赠
                              </label>
                            ) : null}
                          </>
                        ) : (
                          <span className="text-xs text-gray-400">只读</span>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      {/* 新建 */}
      <Modal open={createOpen} title="新建数字邀请码" onClose={() => setCreateOpen(false)} width="max-w-2xl">
        <div className="grid gap-3 md:grid-cols-2">
          <Field label="邀请码（3-10 位纯数字，如 798）">
            <Input value={form.code} onChange={set('code')} placeholder="798" />
            {invalidCode ? <span className="text-xs text-red-600">仅支持 3-10 位纯数字，且不以 0 开头</span> : null}
          </Field>
          <div className="block">
            <span className="mb-1 block text-xs font-medium text-gray-500">空间（可搜索名称或 ID，默认沿用上次选择）</span>
            <SpacePicker
              spaces={spacesQuery.data ?? []}
              value={form.server_id}
              loading={spacesQuery.isLoading}
              onChange={onSpaceChange}
            />
          </div>
          <Field label="合作授权（默认选首个有效授权）">
            <select className="input" value={form.auth_id} onChange={onAuthChange}>
              <option value="">请选择授权</option>
              {authOpts.map((a) => (
                <option key={a.authId} value={a.authId}>#{a.authId} · {a.contractNo}</option>
              ))}
            </select>
          </Field>
          <Field label="主播链上地址（自动带入，可修改）">
            <Input value={form.chain_address} onChange={set('chain_address')} placeholder="0x…" />
          </Field>
          <Field label="专属主播名称（默认取空间名，可修改）">
            <Input value={form.partner_name} onChange={onPartnerNameChange} placeholder="如：小明" />
          </Field>
          <Field label="邀请函标题（自动生成，可修改）">
            <Input value={form.title} onChange={set('title')} placeholder="自动生成，可修改" />
          </Field>
          <Field label="封面图地址（选填，默认留空）">
            <Input value={form.cover_url} onChange={set('cover_url')} placeholder="https://…" />
          </Field>
          <Field label="最大使用次数（默认 0 = 不限）">
            <Input type="number" min="0" value={form.max_uses} onChange={set('max_uses')} />
          </Field>
          <Field label="获取方式（空投给主播 / 商店售卖）">
            <select className="input" value={form.allocation} onChange={set('allocation')}>
              <option value="airdrop">空投给主播（创建即生成凭证）</option>
              <option value="sale">商店售卖（购买后才生成凭证）</option>
            </select>
          </Field>
          {form.allocation === 'sale' ? (
            <Field label="售价（元，用户在商店用空空币购买）">
              <Input type="number" min="0" step="0.01" value={form.price_yuan} onChange={set('price_yuan')} placeholder="如 99" />
            </Field>
          ) : null}
          <Field label="有效期（默认永久有效）">
            <select className="input" value={form.expires_mode} onChange={set('expires_mode')}>
              <option value="forever">永久有效（默认）</option>
              <option value="custom">自定义到期时间</option>
            </select>
            {form.expires_mode === 'custom' ? (
              <Input className="mt-2" type="datetime-local" value={form.expires_local} onChange={set('expires_local')} />
            ) : null}
          </Field>
        </div>
        <p className="mt-3 text-xs text-gray-400">
          除邀请码外均已按默认值填好：空间沿用上次选择、合作授权取首个有效授权并自动带入链上地址、主播名与邀请函标题按空间名生成、使用次数不限、有效期永久、转赠关闭。售卖型靓号在用户购买时才生成凭证，创建时无需主播地址。商店板块分类请在「商店项目」页按空间配置。
        </p>
        {formError ? <div className="mt-3 text-sm text-red-600">{formError}</div> : null}
        <div className="mt-4 flex items-center gap-3">
          <Button
            variant="primary"
            disabled={
              create.isPending || invalidCode || !form.code || !form.server_id || !form.auth_id ||
              (form.allocation === 'airdrop' ? !form.chain_address : !(Number(form.price_yuan) > 0))
            }
            onClick={() => create.mutate()}
          >
            {create.isPending ? '生成中…' : '生成邀请码'}
          </Button>
          <Button onClick={() => setCreateOpen(false)}>取消</Button>
          <span className="text-xs text-gray-400">填好邀请码即可生成；以上默认值均可修改，创建后自动生成邀请凭证</span>
        </div>
      </Modal>

      {/* 编辑 */}
      <Modal open={!!editing} title={`编辑邀请码 ${editing?.code ?? ''}`} onClose={() => setEditing(null)} width="max-w-2xl">
        <div className="grid gap-3 md:grid-cols-2">
          <Field label="邀请函标题"><Input value={editForm.title} onChange={(e) => setEditForm({ ...editForm, title: e.target.value })} /></Field>
          <Field label="专属主播名称"><Input value={editForm.partner_name} onChange={(e) => setEditForm({ ...editForm, partner_name: e.target.value })} /></Field>
          <Field label="封面图地址"><Input value={editForm.cover_url} onChange={(e) => setEditForm({ ...editForm, cover_url: e.target.value })} /></Field>
          <Field label="最大使用次数（0 = 不限）"><Input type="number" min="0" value={editForm.max_uses} onChange={(e) => setEditForm({ ...editForm, max_uses: e.target.value })} /></Field>
          <Field label="获取方式">
            <select className="input" value={editForm.allocation} onChange={(e) => setEditForm({ ...editForm, allocation: e.target.value as InviteAllocation })}>
              <option value="airdrop">空投给主播</option>
              <option value="sale">商店售卖</option>
            </select>
            {editing?.sold ? <span className="mt-1 block text-xs text-gray-400">已售出，获取方式不可更改</span> : null}
          </Field>
          {editForm.allocation === 'sale' ? (
            <Field label="售价（元）">
              <Input type="number" min="0" step="0.01" value={editForm.price_yuan} onChange={(e) => setEditForm({ ...editForm, price_yuan: e.target.value })} />
            </Field>
          ) : null}
          <Field label="有效期（留空 = 永久有效）">
            <Input type="datetime-local" value={editForm.expires_local} onChange={(e) => setEditForm({ ...editForm, expires_local: e.target.value })} />
            {!editForm.expires_local ? <span className="mt-1 block text-xs text-gray-400">当前：永久有效</span> : null}
          </Field>
        </div>
        {edit.error ? <div className="mt-3 text-sm text-red-600">{errText(edit.error, '保存失败')}</div> : null}
        <div className="mt-4 flex gap-3">
          <Button variant="primary" disabled={edit.isPending} onClick={() => edit.mutate()}>{edit.isPending ? '保存中…' : '保存'}</Button>
          <Button onClick={() => setEditing(null)}>取消</Button>
        </div>
      </Modal>

      <ConfirmDialog
        open={!!pendingTransfer}
        title={pendingTransfer?.enabled ? '确认开启转赠？' : '确认关闭转赠？'}
        description={
          <span>
            {pendingTransfer?.enabled
              ? '开启后该邀请码对应的邀请凭证将允许流转，请确认主播已完成实名等合规要求。'
              : '关闭后该邀请凭证将立即冻结，用户无法再转赠。'}
          </span>
        }
        confirmText={pendingTransfer?.enabled ? '确认开启' : '确认关闭'}
        loading={toggleTransfer.isPending}
        onCancel={() => setPendingTransfer(null)}
        onConfirm={() => { if (pendingTransfer) toggleTransfer.mutate(pendingTransfer); }}
      />

      <ConfirmDialog
        open={!!pendingRevoke}
        title="确认撤销该邀请码？"
        description={<span>邀请码 <b>{pendingRevoke?.code}</b> 撤销后将无法用于加入空间，且不可恢复。</span>}
        confirmText="确认撤销"
        loading={revoke.isPending}
        onCancel={() => setPendingRevoke(null)}
        onConfirm={() => revoke.mutate()}
      />
    </div>
  );
}
