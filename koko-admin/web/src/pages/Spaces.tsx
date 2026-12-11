import { useEffect, useState, type FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  api,
  errText,
  fetchSpaceBanner,
  fetchPendingSpaceBanner,
  publishSpaceBanner,
  fetchSpaceBans,
  fetchSpaceHeaderLink,
  fetchSpacePublicJoin,
  moveSpaceChannelOrder,
  type SpaceChannelOrderMove,
  reviewSpaceBanner,
  updateSpaceHeaderLink,
  updateSpacePublicJoin,
} from '../api/client';
import { Badge, Button, Card, EmptyState, Input, PageHeader } from '../components/ui/primitives';
import ConfirmDialog from '../components/ui/ConfirmDialog';

interface SpaceRow {
  id: string;
  name: string;
  owner: string;
  channels: number;
  members: number;
}

interface SpacePage {
  items: SpaceRow[];
  total: number;
  page: number;
  page_size: number;
}

interface MemberRow {
  user_id: string;
  username: string;
  nickname: string;
  roles: any[];
}

interface MemberPage {
  items: MemberRow[];
  total: number;
  page: number;
  page_size: number;
}

interface ChannelRow {
  id: string;
  name: string;
  type: string;
}

type View = 'list' | 'detail';
type Tab = 'members' | 'channels' | 'public-join' | 'link' | 'bans';

export default function Spaces() {
  const [view, setView] = useState<View>('list');
  const [selectedSpace, setSelectedSpace] = useState<SpaceRow | null>(null);
  const [q, setQ] = useState('');
  const [submittedQ, setSubmittedQ] = useState('');
  const [page, setPage] = useState(1);

  const { data, isLoading, error } = useQuery<SpacePage>({
    queryKey: ['spaces', submittedQ, page],
    queryFn: async () => {
      const { data } = await api.get<SpacePage>('/spaces', {
        params: { q: submittedQ, page, page_size: 20 },
      });
      return data;
    },
  });

  function onSearch(e: FormEvent) {
    e.preventDefault();
    setPage(1);
    setSubmittedQ(q.trim());
  }

  function openSpace(s: SpaceRow) {
    setSelectedSpace(s);
    setView('detail');
  }

  if (view === 'detail' && selectedSpace) {
    return <SpaceDetail space={selectedSpace} onBack={() => setView('list')} />;
  }

  return (
    <div>
      <PageHeader title="空间管理" desc="管理空间成员、频道与封禁" />

      <form onSubmit={onSearch} className="mb-4 flex gap-3">
        <Input className="max-w-xs" placeholder="按空间名搜索" value={q} onChange={(e) => setQ(e.target.value)} />
        <Button variant="primary" type="submit">
          搜索
        </Button>
      </form>

      <Card>
        {error ? (
          <div className="p-6 text-sm text-red-600">{errText(error, '空间列表加载失败')}</div>
        ) : (
          <table className="min-w-full divide-y divide-gray-200">
            <thead className="bg-gray-50">
              <tr>
                <th className="th">空间名</th>
                <th className="th">频道数</th>
                <th className="th">成员数</th>
                <th className="th text-right">操作</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-gray-100">
              {isLoading ? (
                <tr>
                  <td className="td text-gray-400" colSpan={4}>
                    加载中…
                  </td>
                </tr>
              ) : data && data.items.length > 0 ? (
                data.items.map((s) => (
                  <tr key={s.id} className="cursor-pointer hover:bg-gray-50" onClick={() => openSpace(s)}>
                    <td className="td font-medium text-gray-900">{s.name}</td>
                    <td className="td text-gray-600">{s.channels}</td>
                    <td className="td text-gray-600">{s.members}</td>
                    <td className="td text-right">
                      <Button variant="ghost" onClick={(e) => { e.stopPropagation(); openSpace(s); }}>
                        查看 →
                      </Button>
                    </td>
                  </tr>
                ))
              ) : (
                <tr>
                  <td colSpan={4}>
                    <EmptyState text="没有匹配的空间" />
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        )}
      </Card>

      {data && data.total > 20 ? (
        <div className="mt-4 flex items-center justify-end gap-3 text-sm text-gray-500">
          <Button variant="secondary" disabled={page <= 1} onClick={() => setPage((p) => p - 1)}>
            上一页
          </Button>
          <span>
            第 {page} 页 / 共 {Math.ceil(data.total / 20)} 页
          </span>
          <Button
            variant="secondary"
            disabled={page >= Math.ceil(data.total / 20)}
            onClick={() => setPage((p) => p + 1)}
          >
            下一页
          </Button>
        </div>
      ) : null}
    </div>
  );
}

// ===== 空间详情（成员 + 频道 + 操作） =====
function SpaceDetail({ space, onBack }: { space: SpaceRow; onBack: () => void }) {
  const [tab, setTab] = useState<Tab>('members');

  return (
    <div>
      <button className="mb-3 text-sm text-indigo-600 hover:underline" onClick={onBack}>
        ← 返回空间列表
      </button>
      <PageHeader title={space.name} desc={`${space.channels} 个频道 / ${space.members} 位成员 / ID: ${space.id.slice(0, 12)}…`} />

      <div className="mb-4 flex gap-2">
        <Button variant={tab === 'members' ? 'primary' : 'secondary'} onClick={() => setTab('members')}>
          成员管理
        </Button>
        <Button variant={tab === 'channels' ? 'primary' : 'secondary'} onClick={() => setTab('channels')}>
          频道管理
        </Button>
        <Button variant={tab === 'public-join' ? 'primary' : 'secondary'} onClick={() => setTab('public-join')}>
          公开加入
        </Button>
        <Button variant={tab === 'link' ? 'primary' : 'secondary'} onClick={() => setTab('link')}>
          头部链接
        </Button>
        <Button variant={tab === 'bans' ? 'primary' : 'secondary'} onClick={() => setTab('bans')}>
          封禁列表
        </Button>
      </div>

      {tab === 'members' ? (
        <MembersPanel spaceId={space.id} />
      ) : tab === 'channels' ? (
        <ChannelsPanel spaceId={space.id} />
      ) : tab === 'public-join' ? (
        <PublicJoinPanel spaceId={space.id} />
      ) : tab === 'link' ? (
        <div className="space-y-4">
          <HeaderLinkPanel spaceId={space.id} />
          <BannerPanel spaceId={space.id} />
        </div>
      ) : (
        <BansPanel spaceId={space.id} />
      )}
    </div>
  );
}

function PublicJoinPanel({ spaceId }: { spaceId: string }) {
  const queryClient = useQueryClient();
  const queryKey = ['space-public-join', spaceId];
  const [confirmOpen, setConfirmOpen] = useState(false);
  const { data, error, isPending } = useQuery({
    queryKey,
    queryFn: () => fetchSpacePublicJoin(spaceId),
  });
  const update = useMutation({
    mutationFn: (discoverable: boolean) => updateSpacePublicJoin(spaceId, discoverable),
    onSuccess: (state) => {
      queryClient.setQueryData(queryKey, state);
      setConfirmOpen(false);
    },
  });

  return (
    <Card className="space-y-3 p-4">
      <h3 className="font-medium">公开加入</h3>
      {isPending ? <p>加载中…</p> : error ? (
        <p role="alert" className="text-red-600">{errText(error, '读取公开加入状态失败')}</p>
      ) : data && (
        <>
          <p className="text-sm text-gray-600">
            开启后，用户可以通过空间 ID 或已绑定此空间的发现页卡片直接加入。
          </p>
          <p className="text-sm">空间 ID {spaceId}</p>
          <p role="status" className="text-sm">当前状态 {data.discoverable ? '已开启' : '已关闭'}</p>
          <Button
            variant={data.discoverable ? 'secondary' : 'primary'}
            disabled={update.isPending}
            onClick={() => {
              update.reset();
              if (data.discoverable) update.mutate(false);
              else setConfirmOpen(true);
            }}
          >
            {update.isPending ? '保存中…' : data.discoverable ? '关闭公开加入' : '开启公开加入'}
          </Button>
          <ConfirmDialog
            open={confirmOpen}
            title="开启公开加入"
            description="开启后，知道空间 ID 的用户可以直接加入，无需邀请码。"
            confirmText="开启公开加入"
            danger={false}
            loading={update.isPending}
            onConfirm={() => update.mutate(true)}
            onCancel={() => { if (!update.isPending) setConfirmOpen(false); }}
          >
            {update.error && <p role="alert" className="text-sm text-red-600">{errText(update.error, '更新公开加入状态失败')}</p>}
          </ConfirmDialog>
          {!confirmOpen && update.error && <p role="alert" className="text-sm text-red-600">{errText(update.error, '更新公开加入状态失败')}</p>}
        </>
      )}
    </Card>
  );
}

// ===== 头部链接（空间头部卡片点击跳转地址） =====
function HeaderLinkPanel({ spaceId }: { spaceId: string }) {
  const queryClient = useQueryClient();
  const [link, setLink] = useState('');
  const [image, setImage] = useState('');
  const [saved, setSaved] = useState(false);

  const { data, isLoading, error } = useQuery({
    queryKey: ['space-header-link', spaceId],
    queryFn: () => fetchSpaceHeaderLink(spaceId),
  });

  useEffect(() => {
    setLink(data?.header_link ?? '');
    setImage(data?.discovery_image ?? '');
  }, [data]);

  const mutation = useMutation({
    mutationFn: () => updateSpaceHeaderLink(spaceId, { header_link: link.trim(), discovery_image: image.trim() }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['space-header-link', spaceId] });
      setSaved(true);
    },
  });

  const isPreviewable = link.startsWith('http://') || link.startsWith('https://');

  return (
    <Card>
      <div className="max-w-2xl space-y-3 p-6">
        {error && <div className="text-sm text-red-600">{errText(error, '读取配置失败')}</div>}
            <div>
              <div className="mb-1 text-sm font-medium text-gray-900">头部跳转链接</div>
              <div className="text-xs text-gray-500">
                点击该空间社区顶部卡片时跳转的地址，每个空间独立配置；留空表示不跳转。仅支持 http:// 或 https:// 地址。
              </div>
            </div>

            <Input
              type="url"
              placeholder="https://example.com/activity"
              value={link}
              disabled={isLoading || mutation.isPending}
              onChange={(e) => {
                setLink(e.target.value);
                setSaved(false);
              }}
            />
            <label className="block space-y-1 text-sm">
              <span>发现页横幅图片地址</span>
              <Input
                type="url"
                placeholder="https://…"
                value={image}
                disabled={isLoading || mutation.isPending}
                onChange={(e) => {
                  setImage(e.target.value);
                  setSaved(false);
                }}
              />
              <span className="block text-xs text-gray-500">留空时使用原空间头图。</span>
            </label>
            {image.startsWith('https://') && (
              <img src={image} alt="发现页横幅预览" referrerPolicy="no-referrer" className="max-h-32 rounded object-cover" />
            )}
        <div className="flex items-center gap-3">
          <Button
            variant="primary"
            disabled={isLoading || !!error || mutation.isPending}
            onClick={() => mutation.mutate()}
          >
            {mutation.isPending ? '保存中…' : '保存'}
          </Button>
          {saved && !mutation.isPending ? <span className="text-sm text-green-600">已保存</span> : null}
        </div>

        {mutation.error ? (
          <div className="text-sm text-red-600">{errText(mutation.error, '保存失败')}</div>
        ) : null}

        {isPreviewable ? (
          <a className="text-sm text-indigo-600 hover:underline" href={link} target="_blank" rel="noreferrer">
            预览链接
          </a>
        ) : null}
      </div>
    </Card>
  );
}

// ===== 空间头图：后台上传 → 审核 → 通过后客户端才显示 =====
function BannerPanel({ spaceId }: { spaceId: string }) {
  const queryClient = useQueryClient();
  const [note, setNote] = useState('');

  const { data, isLoading, error } = useQuery({
    queryKey: ['space-banner', spaceId],
    queryFn: () => fetchSpaceBanner(spaceId),
  });

  const refresh = () => queryClient.invalidateQueries({ queryKey: ['space-banner', spaceId] });

  const [file, setFile] = useState<File | null>(null);
  const [inputVersion, setInputVersion] = useState(0);
  const publish = useMutation({
    mutationFn: (image: File) => publishSpaceBanner(spaceId, image),
    onSuccess: () => {
      setFile(null);
      setInputVersion((version) => version + 1);
      return refresh();
    },
  });

  const review = useMutation({
    mutationFn: ({ action, attachmentId }: { action: 'approve' | 'reject'; attachmentId: string }) =>
      reviewSpaceBanner(spaceId, attachmentId, action, note.trim()),
    onError: refresh,
    onSuccess: () => {
      setNote('');
      refresh();
    },
  });

  const current = data?.current ?? null;
  const pending = data?.pending ?? null;
  const awaitingReview = pending?.status === 'pending';
  const busy = review.isPending || pending?.status === 'reviewing';
  const statusText: Record<string, string> = {
    pending: '待审核',
    reviewing: '审核处理中',
    approved: '已通过',
    rejected: '已驳回',
  };

  return (
    <Card>
      <div className="max-w-2xl space-y-4 p-6">
        <div>
          <div className="mb-1 text-sm font-medium text-gray-900">空间头图审核</div>
          <div className="text-xs text-gray-500">
            审核通过后更新客户端显示的头图，驳回则保留当前头图。
          </div>
        </div>

        {error ? <div className="text-sm text-red-600">{errText(error, '读取头图失败')}</div> : null}

        <div>
          <div className="mb-2 text-xs font-medium text-gray-600">当前显示的头图</div>
          {current ? (
            <div className="flex items-start gap-3">
              <img
                src={current.url}
                alt="当前头图"
                className="h-28 w-64 rounded-lg border border-gray-200 object-cover"
              />
              <span className="text-xs text-gray-400">{current.attachment_id}</span>
            </div>
          ) : (
            <div className="text-xs text-gray-400">未设置，客户端显示默认渐变背景</div>
          )}
        </div>

        <div className="space-y-2">
          <label className="block text-sm font-medium" htmlFor="space-cover-file">上传头图并直接发布</label>
          <input key={inputVersion} id="space-cover-file" type="file" accept="image/png,image/jpeg,image/webp"
            disabled={publish.isPending} onChange={(event) => setFile(event.target.files?.[0] ?? null)} />
          <Button variant="primary" disabled={!file || publish.isPending || busy}
            onClick={() => { if (file) publish.mutate(file); }}>
            {publish.isPending ? '发布中…' : '直接发布'}
          </Button>
          {publish.isError && <div role="alert" className="text-sm text-red-600">{errText(publish.error, '发布失败')}</div>}
          {publish.isSuccess && <div role="status" className="text-sm text-green-700">头图已发布</div>}
        </div>

        {pending ? (
          <div className="space-y-2 rounded-lg border border-gray-200 p-3">
            <div className="flex items-center gap-2 text-xs text-gray-600">
              <span>最近一次提交</span>
              <Badge
                tone={
                  pending.status === 'approved'
                    ? 'green'
                    : pending.status === 'rejected'
                      ? 'red'
                      : 'amber'
                }
              >
                {statusText[pending.status ?? ''] ?? pending.status}
              </Badge>
              {pending.uploaded_by ? <span>由 {pending.uploaded_by} 提交</span> : null}
            </div>
            <PendingBannerPreview key={pending.attachment_id} spaceId={spaceId}
              attachmentId={pending.attachment_id} legacyUrl={pending.url} />
            {pending.status === 'rejected' && pending.note ? (
              <div className="text-xs text-red-600">驳回原因：{pending.note}</div>
            ) : null}
            {awaitingReview ? (
              <>
                <Input
                  placeholder="驳回原因（通过时可不填）"
                  value={note}
                  disabled={busy}
                  onChange={(e) => setNote(e.target.value)}
                />
                <div className="flex items-center gap-3">
                  <Button variant="primary" disabled={busy} onClick={() => review.mutate({ action: 'approve', attachmentId: pending.attachment_id })}>
                    {review.isPending ? '处理中…' : '审核通过并上架'}
                  </Button>
                  <Button
                    variant="secondary"
                    disabled={busy || !note.trim()}
                    onClick={() => review.mutate({ action: 'reject', attachmentId: pending.attachment_id })}
                  >
                    驳回
                  </Button>
                </div>
              </>
            ) : null}
            {review.error ? (
              <div className="text-sm text-red-600">{errText(review.error, '审核失败')}</div>
            ) : null}
          </div>
        ) : isLoading || error ? null : (
          <div className="text-sm text-gray-500">暂无头图审核记录</div>
        )}
      </div>
    </Card>
  );
}

function PendingBannerPreview({ spaceId, attachmentId, legacyUrl }: { spaceId: string; attachmentId: string; legacyUrl: string }) {
  const [url, setUrl] = useState('');
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    if (legacyUrl) return;
    let active = true;
    let objectUrl = '';
    fetchPendingSpaceBanner(spaceId, attachmentId).then((image) => {
      if (!active) return;
      objectUrl = URL.createObjectURL(image);
      setUrl(objectUrl);
    }).catch(() => { if (active) setFailed(true); });
    return () => {
      active = false;
      if (objectUrl) URL.revokeObjectURL(objectUrl);
    };
  }, [spaceId, attachmentId, legacyUrl]);

  const src = legacyUrl || url;
  return src
    ? <img src={src} alt="提交的头图" className="h-28 w-64 rounded-lg border border-gray-200 object-cover" />
    : <div className="text-xs text-gray-500">{failed ? '预览加载失败' : '正在加载预览…'}</div>;
}

function MembersPanel({ spaceId }: { spaceId: string }) {
  const [page, setPage] = useState(1);
  const [action, setAction] = useState<null | { user: MemberRow; type: 'ban' | 'unban' | 'kick' }>(null);
  const queryClient = useQueryClient();

  const { data, isLoading, error } = useQuery<MemberPage>({
    queryKey: ['space-members', spaceId, page],
    queryFn: async () => {
      const { data } = await api.get<MemberPage>(`/spaces/${spaceId}/members`, {
        params: { page, page_size: 20 },
      });
      return data;
    },
  });

  const mutation = useMutation({
    mutationFn: () => {
      if (!action) return Promise.reject(new Error('no target'));
      // 封禁经 BFF 透传 {}（Delta 要求合法 JSON 体）
      if (action.type === 'ban') return api.put(`/spaces/${spaceId}/bans/${action.user.user_id}`, {});
      if (action.type === 'unban') return api.delete(`/spaces/${spaceId}/bans/${action.user.user_id}`);
      return api.delete(`/spaces/${spaceId}/members/${action.user.user_id}`);
    },
    onSuccess: () => {
      setAction(null);
      void queryClient.invalidateQueries({ queryKey: ['space-members'] });
      void queryClient.invalidateQueries({ queryKey: ['space-bans'] });
    },
  });

  const label = action ? (action.type === 'ban' ? '封禁' : action.type === 'unban' ? '解封' : '移出') : '';

  return (
    <Card>
      {error ? (
        <div className="p-6 text-sm text-red-600">{errText(error, '成员加载失败')}</div>
      ) : (
        <>
          <table className="min-w-full divide-y divide-gray-200">
            <thead className="bg-gray-50">
              <tr>
                <th className="th">用户</th>
                <th className="th">昵称</th>
                <th className="th">角色数</th>
                <th className="th text-right">操作</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-gray-100">
              {isLoading ? (
                <tr>
                  <td className="td text-gray-400" colSpan={4}>
                    加载中…
                  </td>
                </tr>
              ) : data && data.items.length > 0 ? (
                data.items.map((m) => (
                  <tr key={m.user_id}>
                    <td className="td">
                      <div className="font-medium text-gray-900">{m.username}</div>
                      <div className="font-mono text-xs text-gray-400">{m.user_id.slice(0, 12)}…</div>
                    </td>
                    <td className="td text-gray-600">{m.nickname || '—'}</td>
                    <td className="td">
                      <Badge tone="gray">{m.roles.length}</Badge>
                    </td>
                    <td className="td">
                      <div className="flex justify-end gap-2">
                        <Button variant="danger" onClick={() => setAction({ user: m, type: 'kick' })}>
                          移出
                        </Button>
                        <Button variant="secondary" onClick={() => setAction({ user: m, type: 'ban' })}>
                          封禁
                        </Button>
                      </div>
                    </td>
                  </tr>
                ))
              ) : (
                <tr>
                  <td colSpan={4}>
                    <EmptyState text="暂无成员" />
                  </td>
                </tr>
              )}
            </tbody>
          </table>

          {data && data.total > 20 ? (
            <div className="flex items-center justify-end gap-3 p-4 text-sm text-gray-500">
              <Button variant="secondary" disabled={page <= 1} onClick={() => setPage((p) => p - 1)}>
                上一页
              </Button>
              <span>
                第 {page} 页 / 共 {Math.ceil(data.total / 20)} 页
              </span>
              <Button
                variant="secondary"
                disabled={page >= Math.ceil(data.total / 20)}
                onClick={() => setPage((p) => p + 1)}
              >
                下一页
              </Button>
            </div>
          ) : null}
        </>
      )}

      <ConfirmDialog
        open={!!action}
        title={`确认${label}该成员？`}
        description={
          action ? (
            <span>
              用户：<b>{action.user.username}</b>
              <br />
              操作后自动写入审计日志，不可撤销。
            </span>
          ) : null
        }
        confirmText={`确认${label}`}
        loading={mutation.isPending}
        onCancel={() => setAction(null)}
        onConfirm={() => mutation.mutate()}
      />
      {mutation.error ? <div className="p-3 text-sm text-red-600">{errText(mutation.error)}</div> : null}
    </Card>
  );
}

function ChannelsPanel({ spaceId }: { spaceId: string }) {
  const [pendingDelete, setPendingDelete] = useState<ChannelRow | null>(null);
  const queryClient = useQueryClient();

  const { data, isLoading, error } = useQuery<{ items: ChannelRow[]; total: number; groups: { id: string; title: string; channels: string[] }[] }>({
    queryKey: ['space-channels', spaceId],
    queryFn: async () => {
      const { data } = await api.get(`/spaces/${spaceId}/channels`);
      return data;
    },
  });

  const deleteMutation = useMutation({
    mutationFn: () => {
      if (!pendingDelete) return Promise.reject(new Error('no target'));
      return api.delete(`/channels/${pendingDelete.id}`);
    },
    onSuccess: () => {
      setPendingDelete(null);
      void queryClient.invalidateQueries({ queryKey: ['space-channels'] });
    },
  });

  const move = useMutation({
    mutationFn: (change: SpaceChannelOrderMove) => moveSpaceChannelOrder(spaceId, change),
    onSettled: () => queryClient.invalidateQueries({ queryKey: ['space-channels', spaceId] }),
  });
  const busy = move.isPending || deleteMutation.isPending;
  const groups = data?.groups ?? [];
  const channelById = new Map(data?.items.map((channel) => [channel.id, channel]));
  const grouped = new Set(groups.flatMap((group) => group.channels ?? []));
  const ungrouped = (data?.items ?? []).filter((channel) => !grouped.has(channel.id));

  const orderButtons = (ids: string[], index: number, label: string, groupId?: string) => (
    <div className="inline-flex gap-2">
      {([-1, 1] as const).map((direction) => (
        <Button key={direction} variant="secondary" disabled={busy || !ids[index + direction]}
          onClick={() => move.mutate({ group_id: groupId, id: ids[index], neighbor_id: ids[index + direction], direction })}>
          <span aria-label={`${direction === -1 ? '上移' : '下移'}${label}`}>{direction === -1 ? '↑ 上移' : '↓ 下移'}</span>
        </Button>
      ))}
    </div>
  );

  const channelRow = (channel: ChannelRow, controls?: React.ReactNode) => (
    <div key={channel.id} className="flex flex-wrap items-center gap-3 border-t border-gray-100 px-4 py-2">
      <div className="min-w-0 flex-1">
        <div className="break-words text-sm font-medium">{channel.name}</div>
        <div className="text-xs text-gray-500">{channel.type} · {channel.id.slice(0, 12)}…</div>
      </div>
      {controls}
      <Button variant="danger" disabled={busy} onClick={() => setPendingDelete(channel)}>删除</Button>
    </div>
  );

  return (
    <Card>
      <div className="space-y-3 p-4">
        {error ? <div role="alert" className="text-sm text-red-600">{errText(error, '频道加载失败')}</div> : null}
        {move.error ? <div role="alert" className="text-sm text-red-600">{errText(move.error, '排序保存失败')}</div> : null}
        {move.isSuccess ? <div role="status" className="text-sm text-green-700">顺序已保存</div> : null}
        {isLoading ? <p className="text-sm text-gray-500">加载中…</p> : null}
        {groups.map((group, index) => (
          <section key={group.id} className="overflow-hidden rounded-lg border border-gray-200">
            <div className="flex flex-wrap items-center justify-between gap-2 bg-gray-50 px-4 py-2">
              <h3 className="text-sm font-semibold">{group.title}</h3>
              {orderButtons(groups.map((item) => item.id), index, group.title)}
            </div>
            {(group.channels ?? []).map((id, channelIndex) => {
              const channel = channelById.get(id);
              return channel ? channelRow(channel, orderButtons(group.channels, channelIndex, channel.name, group.id)) : null;
            })}
          </section>
        ))}
        {ungrouped.length > 0 && (
          <section className="overflow-hidden rounded-lg border border-gray-200">
            <h3 className="bg-gray-50 px-4 py-2 text-sm font-semibold">未分组频道</h3>
            <p className="px-4 py-2 text-xs text-gray-500">将频道加入分组后即可调整顺序。</p>
            {ungrouped.map((channel) => channelRow(channel))}
          </section>
        )}
        {data && groups.length === 0 && ungrouped.length === 0 ? <EmptyState text="暂无频道" /> : null}
      </div>

      <ConfirmDialog
        open={!!pendingDelete}
        title="确认删除该频道？"
        description={
          pendingDelete ? (
            <span>
              频道名：<b>{pendingDelete.name}</b>
              <br />
              类型：{pendingDelete.type}
              <br />
              删除后无法恢复，频道内消息也会被清理。
            </span>
          ) : null
        }
        confirmText="确认删除"
        loading={deleteMutation.isPending}
        onCancel={() => setPendingDelete(null)}
        onConfirm={() => deleteMutation.mutate()}
      />
      {deleteMutation.error ? (
        <div className="p-3 text-sm text-red-600">{errText(deleteMutation.error)}</div>
      ) : null}
    </Card>
  );
}

// ===== 封禁列表（server_bans 数据，支持解封） =====
function BansPanel({ spaceId }: { spaceId: string }) {
  const [pendingUnban, setPendingUnban] = useState<null | { user_id: string; username: string }>(null);
  const queryClient = useQueryClient();

  const { data, isLoading, error } = useQuery({
    queryKey: ['space-bans', spaceId],
    queryFn: () => fetchSpaceBans(spaceId),
  });

  const unbanMutation = useMutation({
    mutationFn: () => {
      if (!pendingUnban) return Promise.reject(new Error('no target'));
      return api.delete(`/spaces/${spaceId}/bans/${pendingUnban.user_id}`);
    },
    onSuccess: () => {
      setPendingUnban(null);
      void queryClient.invalidateQueries({ queryKey: ['space-bans'] });
    },
  });

  return (
    <Card>
      {error ? (
        <div className="p-6 text-sm text-red-600">{errText(error, '封禁列表加载失败')}</div>
      ) : (
        <table className="min-w-full divide-y divide-gray-200">
          <thead className="bg-gray-50">
            <tr>
              <th className="th">用户</th>
              <th className="th">封禁原因</th>
              <th className="th text-right">操作</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-gray-100">
            {isLoading ? (
              <tr>
                <td className="td text-gray-400" colSpan={3}>
                  加载中…
                </td>
              </tr>
            ) : data && data.items.length > 0 ? (
              data.items.map((b) => (
                <tr key={b.user_id}>
                  <td className="td">
                    <div className="font-medium text-gray-900">{b.username || '(已注销用户)'}</div>
                    <div className="font-mono text-xs text-gray-400">{b.user_id.slice(0, 12)}…</div>
                  </td>
                  <td className="td text-gray-600">{b.reason || '—'}</td>
                  <td className="td text-right">
                    <Button variant="secondary" onClick={() => setPendingUnban(b)}>
                      解封
                    </Button>
                  </td>
                </tr>
              ))
            ) : (
              <tr>
                <td colSpan={3}>
                  <EmptyState text="该空间暂无封禁记录" />
                </td>
              </tr>
            )}
          </tbody>
        </table>
      )}

      <ConfirmDialog
        open={!!pendingUnban}
        title="确认解除该用户的封禁？"
        description={
          pendingUnban ? (
            <span>
              用户：<b>{pendingUnban.username || pendingUnban.user_id.slice(0, 12) + '…'}</b>
              <br />
              解封后可重新加入空间，操作写入审计日志。
            </span>
          ) : null
        }
        confirmText="确认解封"
        loading={unbanMutation.isPending}
        onCancel={() => setPendingUnban(null)}
        onConfirm={() => unbanMutation.mutate()}
      />
      {unbanMutation.error ? (
        <div className="p-3 text-sm text-red-600">{errText(unbanMutation.error)}</div>
      ) : null}
    </Card>
  );
}
