import { useState } from 'react';
import type { FinanceLedger } from '../api/client';
import { PageHeader } from '../components/ui/primitives';
import FinanceOverviewPanel from './finance/Overview';
import { RechargesTab, TransactionsTab, VoiceTipsTab, WalletsTab } from './finance/Tabs';

const tabs = [
  { key: 'overview', label: '财务总览' },
  { key: 'transactions', label: '资金流水' },
  { key: 'recharges', label: '充值订单' },
  { key: 'voice-tips', label: '语音打赏' },
  { key: 'wallets', label: '用户钱包' },
] as const;

type TabKey = (typeof tabs)[number]['key'];

export default function Finance() {
  const [tab, setTab] = useState<TabKey>('overview');
  const [ledger, setLedger] = useState<FinanceLedger>('production');
  const visible = tabs.filter((t) => !(ledger === 'sandbox' && t.key === 'recharges'));
  const current = visible.some((t) => t.key === tab) ? tab : 'overview';

  return (
    <>
      <PageHeader title="财务管理" desc="只读对账：数据实时来自生产账本，不会修改任何余额。金额单位为元，空空币按枚计。" />
      <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap gap-1 rounded-lg bg-gray-100 p-1">
          {visible.map((t) => (
            <button
              key={t.key}
              className={`rounded-md px-3 py-1.5 text-sm ${current === t.key ? 'bg-white font-medium text-gray-900 shadow-sm' : 'text-gray-500 hover:text-gray-800'}`}
              onClick={() => setTab(t.key)}
            >
              {t.label}
            </button>
          ))}
        </div>
        <label className="flex items-center gap-2 text-sm text-gray-600">
          账本
          <select className="input w-44" value={ledger} onChange={(e) => setLedger(e.target.value as FinanceLedger)}>
            <option value="production">正式账本</option>
            <option value="sandbox">Apple 沙盒（测试）</option>
          </select>
        </label>
      </div>
      {ledger === 'sandbox' && (
        <p className="mb-4 rounded-md bg-amber-50 px-3 py-2 text-sm text-amber-700">
          当前查看的是 Apple 沙盒测试账本，数据不计入正式收入。
        </p>
      )}
      {current === 'overview' && <FinanceOverviewPanel ledger={ledger} />}
      {current === 'transactions' && <TransactionsTab key={ledger} ledger={ledger} />}
      {current === 'recharges' && <RechargesTab ledger={ledger} />}
      {current === 'voice-tips' && <VoiceTipsTab key={ledger} ledger={ledger} />}
      {current === 'wallets' && <WalletsTab key={ledger} ledger={ledger} />}
    </>
  );
}
