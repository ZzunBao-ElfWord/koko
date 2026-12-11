import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { errText, fetchStore888, updateStore888Price, type Store888Row } from '../api/client';
import { Badge, Button, Card, EmptyState, Input, Modal, PageHeader } from '../components/ui/primitives';
import { Field, useIsSuper } from './chain/chain-shared';

export default function Store888Inventory() {
  const isSuper = useIsSuper();
  const queryClient = useQueryClient();
  const [search, setSearch] = useState('');
  const [query, setQuery] = useState('');
  const [offsets, setOffsets] = useState([0]);
  const [editing, setEditing] = useState<Store888Row | null>(null);
  const [price, setPrice] = useState('');
  const [notice, setNotice] = useState('');
  const offset = offsets[offsets.length - 1];

  const list = useQuery({
    queryKey: ['store-888', query, offset],
    queryFn: () => fetchStore888(query, offset),
  });
  const save = useMutation({
    mutationFn: ({ row, amount }: { row: Store888Row; amount: number }) =>
      updateStore888Price(row.code, amount, row.price),
    onSuccess: (_, { row, amount }) => {
      setEditing(null);
      setNotice(`${row.code} 售价已更新为 ${amount} 空空币`);
    },
    onSettled: () => queryClient.invalidateQueries({ queryKey: ['store-888'] }),
  });

  const amount = Number(price);
  const validPrice = /^\d+$/.test(price) && Number.isSafeInteger(amount) && amount > 0;

  return (
    <>
      <PageHeader title="888 靓号库存" />
      <form
        className="mb-4 flex flex-wrap items-center gap-2"
        onSubmit={(event) => {
          event.preventDefault();
          setQuery(search);
          setOffsets([0]);
        }}
      >
        <Input
          aria-label="搜索 888 靓号"
          placeholder="输入完整靓号或四位尾号"
          inputMode="numeric"
          maxLength={7}
          value={search}
          onChange={(event) => setSearch(event.target.value.replace(/\D/g, ''))}
        />
        <Button type="submit">搜索</Button>
        <Button type="button" onClick={() => void list.refetch()} disabled={list.isFetching}>
          刷新
        </Button>
      </form>
      {notice && <p role="status" className="mb-3 text-sm text-emerald-700">{notice}</p>}
      <Card className="overflow-x-auto">
        {list.isPending ? <EmptyState text="正在读取库存…" /> : list.isError ? (
          <div className="p-4 text-sm text-red-600" role="alert">{errText(list.error, '库存加载失败')}</div>
        ) : list.data.items.length === 0 ? <EmptyState text="没有找到匹配的靓号" /> : (
          <table className="w-full text-left text-sm">
            <thead className="text-gray-500">
              <tr className="border-b">
                <th scope="col" className="px-3 py-2">靓号</th>
                <th scope="col" className="px-3 py-2">售价（空空币）</th>
                <th scope="col" className="px-3 py-2">状态</th>
                {isSuper && <th scope="col" className="px-3 py-2">操作</th>}
              </tr>
            </thead>
            <tbody>
              {list.data.items.map((row) => (
                <tr key={row.code} className="border-b border-gray-100 last:border-0">
                  <td className="px-3 py-2 font-mono font-semibold">{row.code}</td>
                  <td className="px-3 py-2 tabular-nums">{row.price.toLocaleString('zh-CN')}</td>
                  <td className="px-3 py-2">
                    <Badge tone={row.sold ? 'gray' : 'green'}>{row.sold ? '已售' : '待售'}</Badge>
                  </td>
                  {isSuper && (
                    <td className="px-3 py-2">
                      {!row.sold && (
                        <Button
                          variant="ghost"
                          onClick={() => {
                            setEditing(row);
                            setPrice(String(row.price));
                            setNotice('');
                            save.reset();
                          }}
                        >
                          修改售价
                        </Button>
                      )}
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Card>
      {(offsets.length > 1 || list.data?.has_more) && (
        <div className="mt-4 flex items-center justify-end gap-2">
          <Button disabled={offsets.length <= 1 || list.isFetching} onClick={() => setOffsets(offsets.slice(0, -1))}>
            上一页
          </Button>
          <span className="text-sm text-gray-500">第 {offsets.length} 页</span>
          <Button
            disabled={!list.data?.has_more || list.isFetching}
            onClick={() => list.data && setOffsets([...offsets, list.data.next_offset])}
          >
            下一页
          </Button>
        </div>
      )}

      <Modal
        open={editing !== null}
        title={`修改 ${editing?.code ?? ''} 的售价`}
        onClose={() => { if (!save.isPending) setEditing(null); }}
      >
        <form
          onSubmit={(event) => {
            event.preventDefault();
            if (editing && validPrice && amount !== editing.price && !save.isPending) {
              save.mutate({ row: editing, amount });
            }
          }}
        >
          <Field label="售价（空空币）">
            <Input
              aria-label="售价（空空币）"
              inputMode="numeric"
              value={price}
              disabled={save.isPending}
              onChange={(event) => setPrice(event.target.value)}
              autoFocus
            />
          </Field>
          {!validPrice && <p className="mt-2 text-sm text-gray-500">请输入正整数。</p>}
          {save.isError && <p className="mt-2 text-sm text-red-600" role="alert">{errText(save.error, '售价修改失败')}</p>}
          <div className="mt-4 flex gap-2">
            <Button type="submit" variant="primary" disabled={!validPrice || amount === editing?.price || save.isPending}>
              {save.isPending ? '保存中…' : '保存售价'}
            </Button>
            <Button type="button" disabled={save.isPending} onClick={() => setEditing(null)}>取消</Button>
          </div>
        </form>
      </Modal>
    </>
  );
}
