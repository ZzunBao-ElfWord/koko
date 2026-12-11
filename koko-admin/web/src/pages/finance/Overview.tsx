import { useQuery } from '@tanstack/react-query';
import { errText, fetchFinanceOverview, type FinanceGroupRow, type FinanceLedger } from '../../api/client';
import { Card, EmptyState } from '../../components/ui/primitives';
import { Table, coins, label, statusLabels, txTypeLabels, yuan } from './shared';

const okStatuses = new Set(['success', 'credited', 'paid', 'settled']);

function sum(rows: FinanceGroupRow[], pick: (r: FinanceGroupRow) => number, filter = (r: FinanceGroupRow) => okStatuses.has(r.status)) {
  return rows.filter(filter).reduce((acc, r) => acc + pick(r), 0);
}

function Stat({ title, value, hint }: { title: string; value: string; hint?: string }) {
  return (
    <Card className="p-4">
      <div className="text-xs text-gray-500">{title}</div>
      <div className="mt-1 text-xl font-semibold text-gray-900">{value}</div>
      {hint ? <div className="mt-1 text-xs text-gray-400">{hint}</div> : null}
    </Card>
  );
}

export default function FinanceOverviewPanel({ ledger }: { ledger: FinanceLedger }) {
  const q = useQuery({ queryKey: ['finance-overview', ledger], queryFn: () => fetchFinanceOverview(ledger) });
  if (q.isLoading) return <EmptyState text="加载中…" />;
  if (q.isError || !q.data) return <p className="text-sm text-red-600">{errText(q.error, '财务总览加载失败')}</p>;

  const { wallets: w, transactions: tx, voice_tips: tips, recharges } = q.data;
  const rechargeTx = tx.filter((r) => r.type === 'recharge');
  const storeTx = tx.filter((r) => r.type === 'store_purchase');

  return (
    <div className="space-y-6">
      <div className="grid grid-cols-2 gap-4 md:grid-cols-4">
        <Stat title="钱包用户数" value={coins(w.users ?? 0)} />
        <Stat title="用户存量空空币" value={coins(w.kcoin ?? 0)} />
        <Stat title="可提现余额" value={yuan(w.available ?? 0)} />
        <Stat title="提现冻结中" value={yuan(w.frozen ?? 0)} />
        <Stat title="用户累计收益" value={yuan(w.total_income ?? 0)} />
        {ledger === 'production' ? (
          <Stat
            title="支付宝充值（已支付）"
            value={yuan(sum(recharges, (r) => r.amount_cents))}
            hint={`${coins(sum(recharges, (r) => r.coins))} 币 · 待支付 ${coins(sum(recharges, (r) => r.count, (r) => r.status === 'pending'))} 单`}
          />
        ) : (
          <Stat title="Apple 退款待抵扣" value={coins(w.apple_refund_debt ?? 0)} hint="空空币" />
        )}
        <Stat title="充值到账空空币（流水）" value={coins(sum(rechargeTx, (r) => r.coins))} hint="含 Apple 内购" />
        <Stat title="商店消耗空空币" value={coins(Math.abs(sum(storeTx, (r) => r.coins)))} hint="靓号等购买" />
        <Stat
          title="语音打赏"
          value={`${coins(sum(tips, (r) => r.coins, () => true))} 币`}
          hint={`${coins(sum(tips, (r) => r.count, () => true))} 笔 · 产生收益 ${yuan(sum(tips, (r) => r.amount_cents, () => true))}`}
        />
      </div>

      <Card>
        <div className="border-b px-4 py-3 text-sm font-medium text-gray-700">资金流水按类型 / 状态汇总</div>
        {tx.length === 0 ? <EmptyState text="暂无流水" /> : (
          <Table head={['类型', '状态', '笔数', '金额', '空空币变动']}>
            {tx.map((r) => (
              <tr key={`${r.type}:${r.status}`} className="border-t">
                <td className="px-3 py-2">{label(txTypeLabels, r.type ?? '')}</td>
                <td className="px-3 py-2">{label(statusLabels, r.status)}</td>
                <td className="px-3 py-2">{r.count}</td>
                <td className="px-3 py-2">{yuan(r.amount_cents)}</td>
                <td className="px-3 py-2">{coins(r.coins)}</td>
              </tr>
            ))}
          </Table>
        )}
      </Card>
    </div>
  );
}
