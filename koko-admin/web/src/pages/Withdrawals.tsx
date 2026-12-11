import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import axios from 'axios';
import { listWithdrawals, reviewWithdrawal, type WithdrawalAction, type WithdrawalRow } from '../api/client';
import ConfirmDialog from '../components/ui/ConfirmDialog';
import { Button } from '../components/ui/primitives';

const labels: Record<string, string> = {
  pending: '待审核',
  approved: '已通过，待打款',
  rejected: '已拒绝，金额已退回',
  cancelled: '已取消',
  failed: '打款失败，金额已退回',
  paid: '已打款',
};

function message(error: unknown) {
  return axios.isAxiosError(error) && typeof error.response?.data?.message === 'string'
    ? error.response.data.message
    : '请求失败，请重试';
}

export default function Withdrawals() {
  const queryClient = useQueryClient();
  const [page, setPage] = useState(1);
  const [selection, setSelection] = useState<{ row: WithdrawalRow; action: WithdrawalAction } | null>(null);
  const [reference, setReference] = useState('');
  const queue = useQuery({ queryKey: ['withdrawals', page], queryFn: () => listWithdrawals(page) });
  const review = useMutation({
    mutationFn: ({ row, action }: NonNullable<typeof selection>) => reviewWithdrawal(row, action, action === 'paid' || action === 'failed' ? reference.trim() : undefined),
    onSuccess: () => setSelection(null),
    onSettled: () => queryClient.invalidateQueries({ queryKey: ['withdrawals'] }),
  });
  const action = selection?.action ?? 'approve';
  const isPayout = action === 'paid' || action === 'failed';
  const alipay = queue.data?.alipay_payout_enabled === true;
  const startLabel = alipay ? '发起支付宝打款' : '发起模拟打款';
  const queryLabel = alipay ? '查询支付宝结果' : '查询模拟结果';
  const descriptions: Record<WithdrawalAction, string> = {
    approve: '申请将进入待打款状态，金额继续冻结。',
    reject: '冻结金额将退回用户的可用收益。',
    paid: '请先核实收款账号、金额和付款凭证。确认后会记为已打款。',
    failed: '请先查单确认打款已失败且未到账。确认后会退回冻结收益。',
    start_payout: alipay ? '确认后将向本单绑定的支付宝账户发起真实转账。' : '将生成模拟转账单号，申请金额继续冻结。',
    query_payout: alipay ? '按支付宝确认结果更新钱包。' : '查询模拟转账结果，并按结果更新测试钱包。',
  };

  function select(row: WithdrawalRow, action: WithdrawalAction) {
    review.reset();
    setReference('');
    setSelection({ row, action });
  }
  return (
    <section className="mx-auto max-w-6xl space-y-4">
      <h1 className="text-xl font-semibold">提现审核</h1>
      {queue.isLoading && <p>正在加载申请…</p>}
      {queue.error && <p role="alert">{message(queue.error)}</p>}
      {queue.data && (
        <div className="card overflow-x-auto">
          <table className="w-full text-left text-sm">
            <thead><tr>
              {['账号 ID', '申请编号', '申请金额', '收款账号', '申请时间', '状态', '操作'].map((label) => (
                <th key={label} className="p-3">{label}</th>
              ))}
            </tr></thead>
            <tbody>
              {queue.data.items.length === 0 && <tr><td className="p-6 text-center" colSpan={7}>暂无提现申请</td></tr>}
              {queue.data.items.map((row) => (
                <tr key={`${row.user_id}:${row.request_id}`} className="border-t">
                  <td className="p-3">{row.user_id}</td>
                  <td className="p-3 font-mono">{row.request_id}</td>
                  <td className="p-3">¥{(row.amount_cents / 100).toFixed(2)}</td>
                  <td className="p-3">{row.masked_alipay_account ?? '—'}</td>
                  <td className="p-3">{new Date(row.created_at * 1000).toLocaleString()}</td>
                  <td className="p-3">{row.status === 'approved' && row.payout_started ? '打款处理中' : labels[row.status] ?? row.status}</td>
                  <td className="space-x-2 whitespace-nowrap p-3">
                    {row.status === 'pending' && (
                      <>
                        <Button onClick={() => select(row, 'approve')}>通过</Button>
                        <Button variant="secondary" onClick={() => select(row, 'reject')}>拒绝</Button>
                      </>
                    )}
                    {row.status === 'approved' && (queue.data.mock_payout_enabled || alipay) && (
                      row.payout_started
                        ? <Button onClick={() => select(row, 'query_payout')}>{queryLabel}</Button>
                        : alipay && !row.alipay_recipient_verified
                          ? <span className="text-slate-500">待核验收款人实名</span>
                          : <Button onClick={() => select(row, 'start_payout')}>{startLabel}</Button>
                    )}
                    {row.status === 'approved' && !row.payout_started && !queue.data.mock_payout_enabled && !alipay && (
                      <>
                        <Button onClick={() => select(row, 'paid')}>登记已打款</Button>
                        <Button variant="secondary" onClick={() => select(row, 'failed')}>登记打款失败</Button>
                      </>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          <div className="flex justify-end gap-2 p-3">
            <Button variant="secondary" disabled={page === 1} onClick={() => setPage(page - 1)}>上一页</Button>
            <Button variant="secondary" disabled={!queue.data.has_more} onClick={() => setPage(page + 1)}>下一页</Button>
          </div>
        </div>
      )}
      <ConfirmDialog
        open={selection !== null}
        title={{ approve: '通过提现申请', reject: '拒绝提现申请', paid: '登记已打款', failed: '登记打款失败', start_payout: startLabel, query_payout: queryLabel }[action]}
        description={descriptions[action]}
        danger={action === 'reject' || action === 'failed' || (alipay && action === 'start_payout')}
        loading={review.isPending}
        onCancel={() => { if (!review.isPending) setSelection(null); }}
        onConfirm={() => { if (selection && !review.isPending && (!isPayout || /^[A-Za-z0-9_-]{1,100}$/.test(reference.trim()))) review.mutate(selection); }}
      >
        {isPayout && (
          <label className="block text-sm">
            打款结果凭证编号
            <input className="mt-1 w-full rounded border p-2" value={reference}
              maxLength={100} disabled={review.isPending} onChange={(event) => setReference(event.target.value)} />
            <span className="text-xs">请输入字母、数字、连字符或下划线。</span>
          </label>
        )}
        {review.error && <p role="alert" className="text-red-600">{message(review.error)}</p>}
      </ConfirmDialog>
    </section>
  );
}
