import type { ReactNode } from 'react';
import { Button } from '../../components/ui/primitives';

export const yuan = (cents: number) =>
  `¥${(cents / 100).toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`;

export const coins = (n: number) => n.toLocaleString('zh-CN');

export const time = (sec?: number) => (sec ? new Date(sec * 1000).toLocaleString('zh-CN', { hour12: false }) : '—');

export const txTypeLabels: Record<string, string> = {
  recharge: '充值',
  store_purchase: '商店购买',
  gift_spend: '打赏支出',
  voice_income: '打赏收益',
  withdraw: '提现',
  refund: '退款',
};

export const statusLabels: Record<string, string> = {
  success: '成功',
  credited: '已到账',
  pending: '待支付/处理中',
  paid: '已支付',
  failed: '失败',
  refunded: '已退款',
  created: '已创建',
  settled: '已结算',
};

export const label = (map: Record<string, string>, key: string) => map[key] ?? (key || '—');

export function UserCell({ id, name }: { id: string; name?: string }) {
  return (
    <div className="leading-tight">
      <div className="text-gray-900">{name || '—'}</div>
      <div className="font-mono text-xs text-gray-400">{id}</div>
    </div>
  );
}

export function Table({ head, children }: { head: string[]; children: ReactNode }) {
  return (
    <div className="overflow-x-auto">
      <table className="w-full text-sm">
        <thead className="bg-gray-50 text-left text-gray-500">
          <tr>{head.map((h) => <th key={h} className="whitespace-nowrap px-3 py-2 font-medium">{h}</th>)}</tr>
        </thead>
        <tbody>{children}</tbody>
      </table>
    </div>
  );
}

export function Pager({ page, pageSize, total, busy, onPage }: {
  page: number; pageSize: number; total: number; busy: boolean; onPage: (p: number) => void;
}) {
  const pages = Math.max(1, Math.ceil(total / pageSize));
  return (
    <div className="mt-4 flex items-center justify-end gap-2 text-sm text-gray-500">
      <span>共 {total} 条</span>
      <Button disabled={page <= 1 || busy} onClick={() => onPage(page - 1)}>上一页</Button>
      <span>第 {page} / {pages} 页</span>
      <Button disabled={page >= pages || busy} onClick={() => onPage(page + 1)}>下一页</Button>
    </div>
  );
}
