import { useState, type ReactNode } from 'react';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { errText, fetchFinanceList, type FinanceLedger } from '../../api/client';
import { Button, Card, EmptyState, Input } from '../../components/ui/primitives';
import { Pager } from './shared';

export interface SelectFilter {
  key: string;
  label: string;
  options: Record<string, string>;
}

type Kind = 'transactions' | 'recharges' | 'voice-tips' | 'wallets';

// 通用列表：搜索用户 + 下拉筛选 + 日期范围（可关）+ 分页。
export function FinanceList<T>({ kind, ledger, selects = [], dates = true, placeholder, render }: {
  kind: Kind;
  ledger: FinanceLedger;
  selects?: SelectFilter[];
  dates?: boolean;
  placeholder: string;
  render: (items: T[]) => ReactNode;
}) {
  const [draft, setDraft] = useState<Record<string, string>>({});
  const [applied, setApplied] = useState<Record<string, string>>({});
  const [page, setPage] = useState(1);
  const params = { ...applied, ledger, page, page_size: 20 };
  const q = useQuery({
    queryKey: ['finance', kind, params],
    queryFn: () => fetchFinanceList<T>(kind, params),
    placeholderData: keepPreviousData,
  });
  const set = (key: string, value: string) => setDraft((d) => ({ ...d, [key]: value }));

  return (
    <>
      <form
        className="mb-4 flex flex-wrap items-center gap-2"
        onSubmit={(e) => { e.preventDefault(); setApplied(draft); setPage(1); }}
      >
        <Input className="w-64" placeholder={placeholder} value={draft.user ?? ''} onChange={(e) => set('user', e.target.value)} />
        {selects.map((s) => (
          <select key={s.key} aria-label={s.label} className="input w-40" value={draft[s.key] ?? ''} onChange={(e) => set(s.key, e.target.value)}>
            <option value="">{s.label}：全部</option>
            {Object.entries(s.options).map(([v, l]) => <option key={v} value={v}>{l}</option>)}
          </select>
        ))}
        {dates && (
          <>
            <Input type="date" aria-label="开始日期" value={draft.from ?? ''} onChange={(e) => set('from', e.target.value)} />
            <span className="text-gray-400">至</span>
            <Input type="date" aria-label="结束日期" value={draft.to ?? ''} onChange={(e) => set('to', e.target.value)} />
          </>
        )}
        <Button type="submit" variant="primary">查询</Button>
        <Button type="button" onClick={() => { setDraft({}); setApplied({}); setPage(1); }}>重置</Button>
      </form>
      <Card>
        {q.isLoading ? <EmptyState text="加载中…" />
          : q.isError ? <p className="p-4 text-sm text-red-600">{errText(q.error, '查询失败')}</p>
          : !q.data?.items.length ? <EmptyState text="暂无数据" />
          : render(q.data.items)}
      </Card>
      {q.data && q.data.total > 0 && (
        <Pager page={page} pageSize={q.data.page_size} total={q.data.total} busy={q.isFetching} onPage={setPage} />
      )}
    </>
  );
}
