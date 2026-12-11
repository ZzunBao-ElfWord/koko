import type { FinanceLedger, FinanceRechargeRow, FinanceTipRow, FinanceTxRow, FinanceWalletRow } from '../../api/client';
import { Badge } from '../../components/ui/primitives';
import { FinanceList } from './FinanceList';
import { Table, UserCell, coins, label, statusLabels, time, txTypeLabels, yuan } from './shared';

const tone = (s: string) =>
  ['success', 'credited', 'paid', 'settled'].includes(s) ? 'green' : s === 'pending' || s === 'created' ? 'amber' : s ? 'red' : 'gray';

const StatusBadge = ({ s }: { s: string }) => <Badge tone={tone(s)}>{label(statusLabels, s)}</Badge>;
const td = 'whitespace-nowrap px-3 py-2';

export function TransactionsTab({ ledger }: { ledger: FinanceLedger }) {
  return (
    <FinanceList<FinanceTxRow>
      kind="transactions" ledger={ledger} placeholder="用户 ID / 用户名"
      selects={[
        { key: 'type', label: '类型', options: txTypeLabels },
        { key: 'status', label: '状态', options: { success: '成功', credited: '已到账', pending: '处理中', refunded: '已退款' } },
      ]}
      render={(items) => (
        <Table head={['时间', '用户', '类型', '说明', '金额', '空空币', '状态']}>
          {items.map((r) => (
            <tr key={`${r.id}:${r.user_id}:${r.type}`} className="border-t">
              <td className={td}>{time(r.created_at)}</td>
              <td className="px-3 py-2"><UserCell id={r.user_id} name={r.username} /></td>
              <td className={td}>{label(txTypeLabels, r.type)}</td>
              <td className="px-3 py-2"><div>{r.title}</div><div className="text-xs text-gray-400">{r.subtitle}</div></td>
              <td className={td}>{r.amount_cents ? yuan(r.amount_cents) : '—'}</td>
              <td className={td}>{r.coin_delta ? (r.coin_delta > 0 ? '+' : '') + coins(r.coin_delta) : '—'}</td>
              <td className={td}><StatusBadge s={r.status} /></td>
            </tr>
          ))}
        </Table>
      )}
    />
  );
}

export function RechargesTab({ ledger }: { ledger: FinanceLedger }) {
  return (
    <FinanceList<FinanceRechargeRow>
      kind="recharges" ledger={ledger} placeholder="用户 ID / 用户名 / 订单号 / 支付宝交易号"
      selects={[{ key: 'status', label: '状态', options: { pending: '待支付', paid: '已支付', failed: '失败' } }]}
      render={(items) => (
        <Table head={['下单时间', '订单号', '用户', '渠道', '金额', '空空币', '状态', '支付时间']}>
          {items.map((r) => (
            <tr key={r.id} className="border-t">
              <td className={td}>{time(r.created_at)}</td>
              <td className="px-3 py-2 font-mono text-xs">{r.id}{r.trade_no ? <div className="text-gray-400">{r.trade_no}</div> : null}</td>
              <td className="px-3 py-2"><UserCell id={r.user_id} name={r.username} /></td>
              <td className={td}>{r.channel === 'alipay_app' ? '支付宝 App' : r.channel}</td>
              <td className={td}>{yuan(r.amount_cents)}</td>
              <td className={td}>{coins(r.coins)}</td>
              <td className={td}><StatusBadge s={r.status} /></td>
              <td className={td}>{time(r.paid_at)}</td>
            </tr>
          ))}
        </Table>
      )}
    />
  );
}

export function VoiceTipsTab({ ledger }: { ledger: FinanceLedger }) {
  return (
    <FinanceList<FinanceTipRow>
      kind="voice-tips" ledger={ledger} placeholder="打赏人或收款人 ID / 用户名"
      selects={[{ key: 'status', label: '状态', options: { created: '已创建', settled: '已结算' } }]}
      render={(items) => (
        <Table head={['时间', '打赏人', '收款人', '空空币', '分成', '收款人收益', '状态']}>
          {items.map((r) => (
            <tr key={r.id} className="border-t">
              <td className={td}>{time(r.created_at)}</td>
              <td className="px-3 py-2"><UserCell id={r.sender_id} name={r.sender_name} /></td>
              <td className="px-3 py-2"><UserCell id={r.recipient_id} name={r.recipient_name} /></td>
              <td className={td}>{coins(r.coins)}</td>
              <td className={td}>{r.recipient_share_bps / 100}%（{r.coins_per_yuan} 币/元）</td>
              <td className={td}>{yuan(r.income_cents)}</td>
              <td className={td}><StatusBadge s={r.status} /></td>
            </tr>
          ))}
        </Table>
      )}
    />
  );
}

export function WalletsTab({ ledger }: { ledger: FinanceLedger }) {
  return (
    <FinanceList<FinanceWalletRow>
      kind="wallets" ledger={ledger} placeholder="用户 ID / 用户名" dates={false}
      selects={[
        { key: 'sort', label: '排序', options: { kcoin: '空空币', available: '可提现', frozen: '冻结', total_income: '累计收益', updated_at: '最近变动' } },
        { key: 'nonzero', label: '范围', options: { '1': '仅非零钱包' } },
      ]}
      render={(items) => (
        <Table head={['用户', '空空币', '可提现', '冻结', '累计收益', 'Apple 退款待抵扣', '最近变动']}>
          {items.map((r) => (
            <tr key={r.user_id} className="border-t">
              <td className="px-3 py-2"><UserCell id={r.user_id} name={r.username} /></td>
              <td className={td}>{coins(r.kcoin)}</td>
              <td className={td}>{yuan(r.available)}</td>
              <td className={td}>{yuan(r.frozen)}</td>
              <td className={td}>{yuan(r.total_income)}</td>
              <td className={td}>{r.apple_refund_debt ? coins(r.apple_refund_debt) : '—'}</td>
              <td className={td}>{time(r.updated_at)}</td>
            </tr>
          ))}
        </Table>
      )}
    />
  );
}
