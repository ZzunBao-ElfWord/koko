import axios from 'axios';

// ===== 类型（与 BFF 接口契约保持一致；一个接口一个类型，见 AGENTS.md） =====

export type Role = 'super_admin' | 'moderator' | 'operator';

export interface Me {
  id: string;
  username: string;
  role: Role;
}

export interface Page<T> {
  items: T[];
  total: number;
  page: number;
  page_size: number;
}

export interface UserRow {
  id: string;
  username: string;
  flags: number;
  disabled?: boolean; // accounts.disabled：登录冻结（强拦截）
}

export interface SafetyReport {
  id: string;
  author_id?: string;
  target_id?: string;
  target_type?: string;
  reason?: string;
  reason_text?: string;
  context?: string;
  notes?: string;
  status?: unknown;
  at?: number;
}

export interface AuditEntry {
  id: string;
  actor_id: string;
  actor_name: string;
  role: string;
  method: string;
  path: string;
  status: number;
  ip: string;
  ua: string;
  created_at: string;
}

export interface AdminAccount {
  id: string;
  username: string;
  role: Role;
  created_at: string;
}

interface DayCount {
  date: string;
  count: number;
}

export interface StatsOverview {
  totals: {
    users: number;
    servers: number;
    channels: number;
    messages: number;
  };
  new_users_7d: DayCount[];
  new_spaces_7d: DayCount[];
  new_messages_7d: DayCount[];
  dau_7d: DayCount[];
  storage: {
    total_count: number;
    total_bytes: number;
    by_tag: { tag: string; count: number; bytes: number }[];
  };
  top_channels_7d: TopChannel[];
  recent_users: RecentUser[];
  generated_at: string;
}

export interface TopChannel {
  channel_id: string;
  channel: string;
  server: string;
  count: number;
}

export interface RecentUser {
  id: string;
  username: string;
  joined_at: string;
}

export interface SpaceLite {
  id: string;
  name: string;
}

export interface ChannelLite {
  id: string;
  name: string;
  type: string;
}

// 空间封禁记录（server_bans：_id 复合键 {server,user} + reason）
export interface BanRow {
  user_id: string;
  username: string;
  reason: string;
}

// 媒体文件（Autumn 落库：附件/头像/图标等，url 为相对路径）
export interface AttachmentRow {
  id: string;
  tag: string;
  filename: string;
  content_type: string;
  meta_type: string;
  size: number;
  uploaded_at: number; // 毫秒时间戳
  uploader_id: string;
  uploader_name: string;
  used_type: string;
  used_id: string;
  channel_id: string; // 非空表示可定位到消息
  url: string;
}

export interface AttachmentStats {
  total_count: number;
  total_bytes: number;
  by_tag: { tag: string; count: number; bytes: number }[];
}

// 敏感词（后台自有库 koko_admin.banned_words）
export interface BannedWord {
  id: string;
  word: string;
  created_at: string;
  created_by: string;
}

// 用户登录会话（revolt.sessions；token 永不下发前端）
export interface UserSession {
  id: string;
  name: string;
  last_seen: string;
}

// 下游服务健康探测结果
export interface ServiceHealth {
  name: string;
  target: string;
  ok: boolean;
  latency_ms: number;
  error?: string;
}

export interface UserDetail {
  id: string;
  username: string;
  flags: number;
  bio?: string;
  joined_at: string;
  spaces: SpaceLite[];
  recent_messages: {
    id: string;
    channel: string;
    content: string;
    at: string;
  }[];
}

// ===== HTTP 客户端（全应用唯一出口，禁止绕过） =====

export const TOKEN_KEY = 'koko_admin_token';

export const api = axios.create({
  baseURL: '/api/v1',
  timeout: 20000,
});

api.interceptors.request.use((cfg) => {
  const token = localStorage.getItem(TOKEN_KEY);
  if (token) {
    cfg.headers.Authorization = `Bearer ${token}`;
  }
  return cfg;
});

// 401 统一回到登录页（登录页自身的 401 由页面自行处理提示）
let redirecting = false;
api.interceptors.response.use(
  (resp) => resp,
  (err) => {
    if (err?.response?.status === 401 && !window.location.pathname.startsWith('/login')) {
      if (!redirecting) {
        redirecting = true;
        localStorage.removeItem(TOKEN_KEY);
        window.location.assign('/login');
      }
    }
    return Promise.reject(err);
  },
);

// 统一错误文案
export function errText(err: unknown, fallback = '请求失败'): string {
  if (axios.isAxiosError(err)) {
    return (err.response?.data as { message?: string } | undefined)?.message ?? fallback;
  }
  return fallback;
}

// ===== 接口封装 =====

export async function login(username: string, password: Promise<string> | string) {
  const pwd = await password;
  const { data } = await api.post('/auth/login', { username, password: pwd });
  localStorage.setItem(TOKEN_KEY, data.token as string);
  return data.user as Me;
}

export const fetchMe = async (): Promise<Me> => (await api.get<Me>('/auth/me')).data;

interface SpacePublicJoin {
  discoverable: boolean;
}

export async function fetchSpacePublicJoin(spaceId: string): Promise<SpacePublicJoin> {
  return (await api.get<SpacePublicJoin>(`/spaces/${spaceId}/public-join`)).data;
}

export async function updateSpacePublicJoin(spaceId: string, discoverable: boolean): Promise<SpacePublicJoin> {
  return (await api.patch<SpacePublicJoin>(`/spaces/${spaceId}/public-join`, { discoverable })).data;
}

// ===== 空间头部卡片跳转链接（一个空间一个） =====

export interface SpaceHeaderLink {
  header_link: string;
  discovery_image?: string;
}

export async function fetchSpaceHeaderLink(spaceId: string): Promise<SpaceHeaderLink> {
  const { data } = await api.get<SpaceHeaderLink>(`/spaces/${spaceId}/header-link`);
  return data;
}

export function updateSpaceHeaderLink(spaceId: string, changes: Partial<SpaceHeaderLink>) {
  return api.patch(`/spaces/${spaceId}/header-link`, changes);
}

// ===== 空间头图：后台上传，审核通过后写入 Stoat banner =====

export type SpaceBannerStatus = 'pending' | 'reviewing' | 'approved' | 'rejected';

export interface SpaceBannerInfo {
  attachment_id: string;
  url: string;
  status?: SpaceBannerStatus;
  note?: string;
  filename?: string;
  uploaded_at?: string;
  uploaded_by?: string;
  reviewed_at?: string;
  reviewed_by?: string;
}

export interface SpaceBanner {
  current: SpaceBannerInfo | null;
  pending: SpaceBannerInfo | null;
}

export interface SpaceChannelOrderMove {
  group_id?: string;
  id: string;
  neighbor_id: string;
  direction: -1 | 1;
}

export async function moveSpaceChannelOrder(spaceId: string, move: SpaceChannelOrderMove): Promise<void> {
  await api.patch(`/spaces/${spaceId}/channels/order`, move);
}

export async function fetchSpaceBanner(spaceId: string): Promise<SpaceBanner> {
  const { data } = await api.get<SpaceBanner>(`/spaces/${spaceId}/banner`);
  return data;
}

export async function publishSpaceBanner(spaceId: string, file: File): Promise<void> {
  const form = new FormData();
  form.set('file', file);
  await api.post(`/spaces/${spaceId}/banner`, form);
}

export async function fetchPendingSpaceBanner(spaceId: string, id: string): Promise<Blob> {
  const { data } = await api.get<Blob>(`/spaces/${spaceId}/banner/preview/${id}`, { responseType: 'blob' });
  return data;
}

export async function reviewSpaceBanner(
  spaceId: string,
  attachmentId: string,
  action: 'approve' | 'reject',
  note = '',
): Promise<SpaceBanner> {
  const { data } = await api.post<SpaceBanner>(`/spaces/${spaceId}/banner/review`, {
    attachment_id: attachmentId,
    action,
    note,
  });
  return data;
}

export const fetchStats = async (): Promise<StatsOverview> =>
  (await api.get<StatsOverview>('/stats/overview')).data;

export async function fetchUsers(q: string, page: number): Promise<Page<UserRow>> {
  const { data } = await api.get<Page<UserRow>>('/users', {
    params: { q, page, page_size: 20 },
  });
  return data;
}

export function setUserFlag(id: string, flag: string) {
  return api.post(`/users/${id}/flag`, { flag });
}

export function clearUserFlag(id: string, flag: string) {
  return api.delete(`/users/${id}/flag/${flag}`);
}

// 冻结/解冻登录：写 accounts.disabled，冻结时后端同步删除全部会话
export function setAccountFrozen(id: string, frozen: boolean) {
  return api.post(`/users/${id}/freeze`, { frozen });
}

// 全站消息搜索结果（比频道列表多空间/频道名与时间）
export interface MessageSearchHit {
  id: string;
  channel: string;
  channel_name: string;
  server_name: string;
  author_id: string;
  author: string;
  content: string;
  at: string;
  hit_words: string[]; // 命中的敏感词；空数组 = 未命中
}

export async function searchMessages(params: {
  q: string;
  author?: string;
  days: number;
}): Promise<{ items: MessageSearchHit[]; days: number; capped: boolean; max_rows: number }> {
  const { data } = await api.get('/messages/search', { params });
  return data;
}

// 通过带认证头的 XHR 拉取 CSV 并触发浏览器下载（window.open 无法带 JWT 头）
export async function downloadCsv(path: string, params?: Record<string, string>): Promise<void> {
  const res = await api.get(path, { params, responseType: 'blob' });
  const url = URL.createObjectURL(res.data as Blob);
  const a = document.createElement('a');
  a.href = url;
  const disp = (res.headers['content-disposition'] as string | undefined) ?? '';
  const m = /filename="?([^"]+)"?/.exec(disp);
  a.download = m ? m[1] : 'export.csv';
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}

export async function fetchReports(status: string): Promise<{ items: SafetyReport[] }> {
  const { data } = await api.get<{ items: SafetyReport[] }>('/reports', {
    params: { status },
  });
  return data;
}

// 举报状态流转：Resolved（核实处理）/ Rejected（驳回）
export function setReportStatus(id: string, status: 'Resolved' | 'Rejected', note: string) {
  return api.post(`/reports/${id}/status`, { status, note });
}

export async function fetchSpacesLite(): Promise<SpaceLite[]> {
  // 空间数量级很小，单页 100 足够；超出则循环拉取（上限 5 页兜底）
  const first = await api.get<Page<SpaceLite>>('/spaces', { params: { page: 1, page_size: 100 } });
  const items = [...first.data.items];
  const pages = Math.min(5, Math.ceil(first.data.total / 100));
  for (let p = 2; p <= pages; p++) {
    const next = await api.get<Page<SpaceLite>>('/spaces', { params: { page: p, page_size: 100 } });
    items.push(...next.data.items);
  }
  return items;
}

export async function fetchSpaceChannels(spaceId: string): Promise<ChannelLite[]> {
  const { data } = await api.get<{ items: ChannelLite[] }>(`/spaces/${spaceId}/channels`);
  return data.items;
}

export async function fetchSpaceBans(spaceId: string): Promise<{ items: BanRow[]; total: number }> {
  const { data } = await api.get(`/spaces/${spaceId}/bans`);
  return data;
}

export async function fetchAttachments(tag: string, page: number): Promise<Page<AttachmentRow>> {
  const { data } = await api.get<Page<AttachmentRow>>('/attachments', {
    params: { tag, page, page_size: 20 },
  });
  return data;
}

export async function fetchAttachmentStats(): Promise<AttachmentStats> {
  const { data } = await api.get<AttachmentStats>('/attachments/stats');
  return data;
}

// 文件服务主域（与客户端同源部署，Autumn 挂在主域 /autumn 路径下）
export const FILE_BASE = 'https://kokokongkong.com';

// 后端返回的 /autumn/{tag}/{id} 相对路径拼成可访问的绝对地址
export function fileUrl(path: string): string {
  return FILE_BASE + path;
}

export async function fetchUserDetail(id: string): Promise<UserDetail> {
  const { data } = await api.get<UserDetail>(`/users/${id}/profile`);
  return data;
}

export async function fetchAudit(page: number, f: AuditFilter = {}): Promise<Page<AuditEntry>> {
  const { data } = await api.get<Page<AuditEntry>>('/audit', {
    params: { page, page_size: 50, ...f },
  });
  return data;
}

// 审计日志筛选条件（空值不传给后端）
export interface AuditFilter {
  method?: string;
  actor?: string;
  q?: string;
}

export async function fetchAdminUsers(): Promise<{ items: AdminAccount[] }> {
  const { data } = await api.get<{ items: AdminAccount[] }>('/admin-users');
  return data;
}

export function createAdminUser(body: { username: string; password: string; role: Role }) {
  return api.post('/admin-users', body);
}

// super_admin 重置任意后台账号密码
export function resetAdminPassword(id: string, password: string) {
  return api.put(`/admin-users/${id}/password`, { password });
}

// super_admin 删除后台账号（禁止删自己；至少保留一个 super_admin）
export function deleteAdminUser(id: string) {
  return api.delete(`/admin-users/${id}`);
}

// ===== 敏感词命中统计 =====
export interface BannedWordStat {
  word: string;
  hits: number;
  users: number;
}

export interface BannedWordStats {
  items: BannedWordStat[];
  days: number;
  scanned: number;
  capped: boolean;
}

export function fetchBannedWordStats(days = 7) {
  return api
    .get<BannedWordStats>('/banned-words/stats', { params: { days } })
    .then((r) => r.data);
}

// ===== 语音房操作历史 =====
export interface VoiceHistoryItem {
  _id?: string;
  actor?: string;
  role?: string;
  method?: string;
  path?: string;
  status?: number;
  ip?: string;
  created_at?: string;
}

export function fetchVoiceHistory(page = 1, pageSize = 20) {
  return api
    .get<{ items: VoiceHistoryItem[]; total: number; page: number; page_size: number }>(
      '/voice/history',
      { params: { page, page_size: pageSize } },
    )
    .then((r) => r.data);
}

// 修改自己的密码（需验证旧密码）
export function changePassword(oldPassword: string, newPassword: string) {
  return api.post('/auth/change-password', {
    old_password: oldPassword,
    new_password: newPassword,
  });
}

// ===== 敏感词库 =====
export async function fetchBannedWords(): Promise<{ items: BannedWord[] }> {
  const { data } = await api.get<{ items: BannedWord[] }>('/banned-words');
  return data;
}

export function addBannedWord(word: string) {
  return api.post('/banned-words', { word });
}

export function removeBannedWord(id: string) {
  return api.delete(`/banned-words/${id}`);
}

// ===== 用户会话管理 =====
export async function fetchUserSessions(userId: string): Promise<{ items: UserSession[]; total: number }> {
  const { data } = await api.get<{ items: UserSession[]; total: number }>(`/users/${userId}/sessions`);
  return data;
}

// 删除会话 = 该设备立即被踢下线
export function deleteUserSession(userId: string, sessionId: string) {
  return api.delete(`/users/${userId}/sessions/${sessionId}`);
}

// 删除媒体文件（Autumn 会同时清理 Mongo 索引与 MinIO 对象）
export function deleteAttachment(id: string) {
  return api.delete(`/attachments/${id}`);
}

// ===== 服务健康 =====
export async function fetchSystemHealth(): Promise<{ items: ServiceHealth[]; checked_at: string }> {
  const { data } = await api.get<{ items: ServiceHealth[]; checked_at: string }>('/system/health');
  return data;
}

// ===== 运营公告板 =====
export interface Announcement {
  id: string;
  title: string;
  content: string;
  active: boolean;
  created_at: string;
  created_by: string;
  updated_at?: string;
}

export async function fetchAnnouncements(): Promise<{ items: Announcement[] }> {
  const { data } = await api.get<{ items: Announcement[] }>('/announcements');
  return data;
}

export function createAnnouncement(body: { title: string; content: string }) {
  return api.post('/announcements', body);
}

export function updateAnnouncement(id: string, body: { title: string; content: string }) {
  return api.patch(`/announcements/${id}`, body);
}

// 启用公告会自动停用其余（单公告位）
export function setAnnouncementActive(id: string, active: boolean) {
  return api.patch(`/announcements/${id}/active`, { active });
}

export function deleteAnnouncement(id: string) {
  return api.delete(`/announcements/${id}`);
}

// ===== 语音房管理（声网 Agora） =====
export interface VoiceRoom {
  room: string; // 声网频道名（= Stoat 频道 ID）
  channel_name: string;
  server_name: string;
  num_participants: number;
  created_at?: string;
}

export interface VoiceParticipant {
  identity: string; // 声网数字 uid（踢人接口入参）
  user_id: string; // Stoat 用户 ULID（映射缺失时为空）
  username: string;
  role: string; // broadcaster / audience
  state?: string;
  joined_at?: string;
}

export async function fetchVoiceRooms(): Promise<{ items: VoiceRoom[] }> {
  const { data } = await api.get<{ items: VoiceRoom[] }>('/voice/rooms');
  return data;
}

export async function fetchVoiceParticipants(room: string): Promise<{ items: VoiceParticipant[]; room: string }> {
  const { data } = await api.get<{ items: VoiceParticipant[]; room: string }>(
    `/voice/rooms/${encodeURIComponent(room)}/participants`,
  );
  return data;
}

// 解散房间：所有参与者被强制断开
export function deleteVoiceRoom(room: string) {
  return api.delete(`/voice/rooms/${encodeURIComponent(room)}`);
}

// 移出参与者（不封禁账号）
export function kickVoiceParticipant(room: string, identity: string) {
  return api.delete(`/voice/rooms/${encodeURIComponent(room)}/participants/${encodeURIComponent(identity)}`);
}

// ===== 连接精灵链（NFT 融合） =====

// linksprite-backend /api/health 返回的服务与链状态
export interface ChainHealth {
  service: string;
  status: string;
  chainEnabled: boolean;
  chainConnected: boolean;
  chainId: string;
  groupId: string;
  blockNumber: number;
}

// 链服务统一返回结构（Result<T>）
export interface ChainResult<T = unknown> {
  code: number;
  message: string;
  data: T;
}

// 链上写操作返回的交易凭据
export interface ChainTx {
  txHash?: string;
  blockNumber?: string;
  status?: string;
  message?: string;
}

// 统一走 BFF 透传代理 /api/v1/chain/<rest>（GET 查询 moderator+；写操作仅 super_admin，BFF 强制）
// params 拼到 query string；Spring @RequestParam 与 @PathVariable 均可直接命中
export const chainApi = {
  async get<T = unknown>(path: string, params?: Record<string, string | number>): Promise<ChainResult<T>> {
    const { data } = await api.get<ChainResult<T>>(`/chain/${path}`, { params });
    return data;
  },
  async post(
    path: string,
    body?: unknown,
    params?: Record<string, string | number | boolean>,
  ): Promise<ChainResult> {
    const { data } = await api.post<ChainResult>(`/chain/${path}`, body ?? {}, { params });
    return data;
  },
};

// ===== 邀请码配置（数字邀请码 + 内部凭证；对外不出现 NFT 字样） =====

export interface InviteCodeRow {
  id: string;
  code: string;
  server_id: string;
  server_name: string;
  partner_name: string;
  status: string;
  max_uses: number;
  used_count: number;
  expires_at_ms: number;
  transfer_enabled: boolean;
  chain_ready: boolean;
  pause_pending?: boolean;
  title: string;
  cover_url: string;
  category?: InviteCategory;
  allocation?: InviteAllocation;
  allocation_name?: string;
  price_cents?: number;
  sold?: boolean;
  sold_at_ms?: number;
  created_at: string;
  updated_at: string;
  // 仅 super_admin 可见
  stoat_code?: string;
  auth_id?: string;
  chain_address?: string;
  owner_address?: string;
  token_id?: string;
  tx_hash?: string;
  paused?: boolean;
}

/// 商店分类：官方产品 / 社区产品 / 主播产品（以「项目=空间」为配置层级）
export type InviteCategory = 'official' | 'community' | 'anchor';

/// 获取方式：空投给主播 / 商店售卖
export type InviteAllocation = 'airdrop' | 'sale';

/// 商店项目 = 一个空间靓号项目
export interface StoreProjectRow {
  server_id: string;
  server_name: string;
  name: string;
  description: string;
  cover_url: string;
  category: InviteCategory;
  category_name: string;
  listed: boolean;
  sort: number;
  item_count: number;
  available_count: number;
  sale_count: number;
  airdrop_count: number;
  total_used: number;
  configured: boolean;
}

export interface InviteCodeCreate {
  code: string;
  server_id: string;
  channel_id?: string;
  auth_id: string;
  chain_address: string;
  koko_user_id?: string;
  partner_name?: string;
  title?: string;
  cover_url?: string;
  max_uses?: number;
  expires_at_ms?: number;
  category?: InviteCategory;
  allocation?: InviteAllocation;
  price_cents?: number;
}

export interface InviteCodeUpdate {
  title?: string;
  cover_url?: string;
  partner_name?: string;
  max_uses?: number;
  expires_at_ms?: number;
  transfer_enabled?: boolean;
  category?: InviteCategory;
  allocation?: InviteAllocation;
  price_cents?: number;
}

export async function fetchInviteCodes(q: string, status: string, page: number): Promise<Page<InviteCodeRow>> {
  const { data } = await api.get<Page<InviteCodeRow>>('/invite-codes', {
    params: { q, status, page, page_size: 20 },
  });
  return data;
}

export function createInviteCode(body: InviteCodeCreate) {
  return api.post('/invite-codes', body);
}

export function updateInviteCode(code: string, body: InviteCodeUpdate) {
  return api.patch(`/invite-codes/${code}`, body);
}

export interface Store888Row {
  code: string;
  price: number;
  sold: boolean;
}

export async function fetchStore888(query: string, offset: number) {
  const { data } = await api.get<{ items: Store888Row[]; next_offset: number; has_more: boolean }>('/store-888', {
    params: { q: query, offset },
  });
  return data;
}

export function updateStore888Price(code: string, price: number, expectedPrice: number) {
  return api.patch(`/store-888/${encodeURIComponent(code)}/price`, { price, expected_price: expectedPrice });
}

export async function fetchStoreProjects(): Promise<StoreProjectRow[]> {
  const { data } = await api.get<{ items: StoreProjectRow[] }>('/store-projects');
  return data.items ?? [];
}

export function saveStoreProject(
  serverId: string,
  body: {
    name: string;
    description?: string;
    cover_url?: string;
    category: InviteCategory;
    listed: boolean;
    sort: number;
  },
) {
  return api.put(`/store-projects/${encodeURIComponent(serverId)}`, body);
}

export function deleteStoreProject(serverId: string) {
  return api.delete(`/store-projects/${encodeURIComponent(serverId)}`);
}

export function revokeInviteCode(code: string) {
  return api.post(`/invite-codes/${code}/revoke`);
}

// 链上冻结状态与业务状态不一致时手动重试（仅 super_admin）
export function syncInviteCodePause(code: string) {
  return api.post(`/invite-codes/${code}/sync-pause`);
}

// 从链上拉取当前持有人写回业务库（仅 super_admin）
export function syncInviteCodeOwner(code: string) {
  return api.post(`/invite-codes/${code}/sync-owner`);
}

// 可用的 B2B 授权（创建邀请码时选择合作授权）
export async function fetchAuthOptions(): Promise<{ authId: string; ipOwner: string; contractNo: string; valid: boolean }[]> {
  const res = await chainApi.get<{ authId: string; ipOwner: string; contractNo: string; valid: boolean }[]>('auth/list');
  return res.code === 200 && Array.isArray(res.data) ? res.data : [];
}

// ===== B 端合作申请（BFF 原生，非链代理） =====

export type B2bStatus = 'pending' | 'contacted' | 'signed' | 'active' | 'rejected';

export interface B2bApplication {
  id: string;
  company: string;
  contact: string;
  phone: string;
  ip_type: string;
  work_desc: string;
  expected_volume?: number;
  status: B2bStatus;
  created_at: string;
  updated_at?: string;
  handled_by?: string;
}

export async function fetchB2bApplications(): Promise<{ items: B2bApplication[] }> {
  const { data } = await api.get<{ items: B2bApplication[] }>('/b2b/applications');
  return data;
}

export async function updateB2bApplicationStatus(id: string, status: B2bStatus) {
  const { data } = await api.patch(`/b2b/applications/${id}`, { status });
  return data;
}

export interface WithdrawalRow {
  user_id: string;
  request_id: string;
  amount_cents: number;
  masked_alipay_account?: string;
  payout_started?: boolean;
  alipay_recipient_verified?: boolean;
  status: string;
  created_at: number;
}

export function listWithdrawals(page: number) {
  return api.get<{ items: WithdrawalRow[]; has_more: boolean; mock_payout_enabled?: boolean; alipay_payout_enabled?: boolean }>('/withdrawals', { params: { page } })
    .then(({ data }) => data);
}

export type WithdrawalAction = 'approve' | 'reject' | 'paid' | 'failed' | 'start_payout' | 'query_payout';

export function reviewWithdrawal(row: WithdrawalRow, action: WithdrawalAction, reference?: string) {
  return api.post('/withdrawals/review', {
    user_id: row.user_id,
    request_id: row.request_id,
    action,
    ...(reference ? { reference } : {}),
  });
}

export interface DiscoveryCard {
  space_id?: string;
  icon?: string;
  title: string;
  description: string;
  image: string;
}

export const fetchDiscoveryCards = async () =>
  (await api.get<Record<string, DiscoveryCard>>('/discovery/cards')).data;

export const saveDiscoveryCards = async (cards: Record<string, DiscoveryCard | null>) =>
  (await api.patch<Record<string, DiscoveryCard>>('/discovery/cards', cards)).data;

export async function uploadDiscoveryImage(file: File) {
  const form = new FormData();
  form.append('file', file);
  return (await api.post<{ image: string }>('/discovery/images', form)).data.image;
}

export async function findDiscoverySpaces(q: string) {
  return (await api.get<{ items: { id: string; name: string }[] }>('/spaces', {
    params: { q, page_size: 20 },
  })).data.items;
}

// ===== 财务管理（只读对账，仅 super_admin） =====

export type FinanceLedger = 'production' | 'sandbox';

export interface FinanceGroupRow {
  type?: string;
  status: string;
  count: number;
  amount_cents: number;
  coins: number;
}

export interface FinanceOverview {
  ledger: FinanceLedger;
  wallets: Partial<Record<'users' | 'kcoin' | 'available' | 'frozen' | 'total_income' | 'apple_refund_debt', number>>;
  transactions: FinanceGroupRow[];
  voice_tips: FinanceGroupRow[];
  recharges: FinanceGroupRow[];
}

export interface FinanceTxRow {
  id: string;
  user_id: string;
  username?: string;
  type: string;
  title: string;
  subtitle: string;
  amount_cents: number;
  coin_delta: number;
  status: string;
  created_at: number;
}

export interface FinanceRechargeRow {
  id: string;
  user_id: string;
  username?: string;
  channel: string;
  amount_cents: number;
  coins: number;
  status: string;
  trade_no?: string;
  created_at: number;
  paid_at?: number;
}

export interface FinanceTipRow {
  id: string;
  channel_id: string;
  sender_id: string;
  sender_name?: string;
  recipient_id: string;
  recipient_name?: string;
  coins: number;
  income_cents: number;
  recipient_share_bps: number;
  coins_per_yuan: number;
  status: string;
  created_at: number;
}

export interface FinanceWalletRow {
  user_id: string;
  username?: string;
  kcoin: number;
  available: number;
  frozen: number;
  total_income: number;
  apple_refund_debt: number;
  updated_at: number;
}

export type FinanceQuery = Record<string, string | number | undefined>;

export const fetchFinanceOverview = async (ledger: FinanceLedger) =>
  (await api.get<FinanceOverview>('/finance/overview', { params: { ledger } })).data;

export const fetchFinanceList = async <T,>(kind: 'transactions' | 'recharges' | 'voice-tips' | 'wallets', params: FinanceQuery) =>
  (await api.get<Page<T>>(`/finance/${kind}`, { params })).data;
