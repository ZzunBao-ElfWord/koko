import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { errText, fetchDiscoveryCards, findDiscoverySpaces, saveDiscoveryCards, uploadDiscoveryImage, type DiscoveryCard } from '../api/client';
import { Button, Card, Input, PageHeader } from '../components/ui/primitives';

const sections = [
  { key: 'official', title: '官方推荐' },
  { key: 'popular', title: '热门推荐' },
  { key: 'ecosystem', title: '主播达人' },
  { key: 'other', title: '其他推荐' },
];
const emptyCard: DiscoveryCard = { title: '', description: '', image: '' };

function SpacePicker({ value, onChange }: {
  value: string;
  onChange: (id: string) => void;
}) {
  const [search, setSearch] = useState('');
  const spaces = useQuery({ queryKey: ['discovery-spaces', search], queryFn: () => findDiscoverySpaces(search) });
  return (
    <div className="space-y-2">
      <label className="block text-sm">
        跳转空间 ID
        <Input value={value} maxLength={26} placeholder="可直接填写，留空时卡片不可跳转" onChange={(e) => onChange(e.target.value)} />
      </label>
      <Input aria-label="搜索空间" placeholder="按空间名搜索" value={search} onChange={(e) => setSearch(e.target.value)} />
      <select aria-label="选择空间" className="w-full rounded border border-gray-300 bg-white p-2 text-sm" value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">选择空间</option>
        {value && !spaces.data?.some((item) => item.id === value) && <option value={value}>{value}</option>}
        {spaces.data?.map((item) => <option key={item.id} value={item.id}>{item.name} · {item.id.slice(-6)}</option>)}
      </select>
      {spaces.error && <p role="alert">查询失败，可以直接填写空间 ID。</p>}
    </div>
  );
}

export default function DiscoveryCards() {
  const queryClient = useQueryClient();
  const query = useQuery({ queryKey: ['discovery-cards'], queryFn: fetchDiscoveryCards });
  const [draft, setDraft] = useState<Record<string, DiscoveryCard | null>>({});
  const cards = { ...query.data, ...draft };
  const save = useMutation({ mutationFn: saveDiscoveryCards, onSuccess: (data) => {
    queryClient.setQueryData(['discovery-cards'], data);
    setDraft({});
  } });

  const upload = useMutation({
    mutationFn: ({ file }: { key: string; field: 'image' | 'icon'; file: File }) => uploadDiscoveryImage(file),
    onSuccess: (image, { key, field }) => changeCard(key, field, image),
  });

  function changeCard(key: string, field: keyof DiscoveryCard, value: string) {
    save.reset();
    setDraft((current) => ({
      ...current,
      [key]: { ...(current[key] ?? cards[key] ?? emptyCard), [field]: value },
    }));
  }

  function removeCard(key: string) {
    save.reset();
    setDraft((current) => {
      if (query.data?.[key]) return { ...current, [key]: null };
      const next = { ...current };
      delete next[key];
      return next;
    });
  }

  function editor(key: string, label: string, cover = false) {
    const card = cards[key] ?? emptyCard;
    const change = (field: keyof DiscoveryCard, value: string) => changeCard(key, field, value);
    return (
      <fieldset key={key} className="space-y-2" disabled={save.isPending || upload.isPending}>
        <legend className="mb-1 text-sm font-medium">{label}</legend>
        {!cover && <>
          <Input aria-label={label + '标题'} placeholder="标题" maxLength={60} value={card.title} onChange={(e) => change('title', e.target.value)} />
          <Input aria-label={label + '简介'} placeholder="简介" maxLength={160} value={card.description} onChange={(e) => change('description', e.target.value)} />
          <SpacePicker value={card.space_id ?? ''} onChange={(id) => change('space_id', id)} />
          {key.startsWith('ecosystem-') && <p className="text-sm text-gray-500">自动使用空间创建者的头像。标题留空时显示创建者昵称。</p>}
        </>}
        {(key.startsWith('official-') || key.startsWith('popular-')
          ? (['image', 'icon'] as const)
          : (['image'] as const)
        ).map((field) => {
          const labelText = cover ? '区块横幅' : field === 'icon' || key.startsWith('ecosystem-') || key.startsWith('other-')
            ? '卡片图标' : '封面图';
          const active = upload.variables?.key === key && upload.variables.field === field;
          return (
            <div key={field} className="space-y-2">
              <label className="block text-sm">
                <span className="mb-1 block">{labelText}（PNG、JPEG、WebP，最多 2 MB）</span>
                <Input type="file" accept="image/png,image/jpeg,image/webp" onChange={(e) => {
                  const file = e.target.files?.[0];
                  if (file) upload.mutate({ key, field, file });
                  e.target.value = '';
                }} />
              </label>
              {active && upload.isPending && <p>上传中…</p>}
              {active && upload.isError && <p role="alert">{errText(upload.error, '上传失败')}</p>}
              {card[field] && <>
                <img src={card[field]} alt={label + labelText + '预览'} referrerPolicy="no-referrer" className={field === 'icon' ? 'size-12 rounded object-cover' : 'max-h-28 rounded object-cover'} />
                <Button variant="secondary" onClick={() => change(field, '')}>移除{labelText}</Button>
              </>}
            </div>
          );
        })}
        {!cover && <Button variant="secondary" onClick={() => removeCard(key)}>删除卡片</Button>}
      </fieldset>
    );
  }

  if (query.isPending) return <p>正在读取卡片配置…</p>;
  if (query.isError) return <p role="alert">{errText(query.error, '读取卡片配置失败')}</p>;
  return (
    <div className="mb-6 space-y-4">
      <PageHeader title="发现页管理" desc="填写标题即可展示卡片。主播达人和其他推荐的条目图片用于列表图标。" />
      {sections.map((section) => (
        <Card key={section.key}>
          <div className="space-y-4 p-4">
            <h2 className="font-medium">{section.title}</h2>
            {section.key === 'ecosystem' && editor('ecosystem-cover', '区块横幅', true)}
            <div className="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
              {Object.keys(cards)
                .filter((key) => key.startsWith(section.key + '-') && key !== 'ecosystem-cover' && cards[key] !== null)
                .sort()
                .map((key, index) => editor(key, '卡片 ' + (index + 1)))}
            </div>
            <Button variant="secondary" disabled={save.isPending || upload.isPending} onClick={() => {
              const key = section.key + '-' + Date.now() + '-' + crypto.randomUUID().replaceAll('-', '');
              setDraft((current) => ({ ...current, [key]: emptyCard }));
              save.reset();
            }}>新增卡片</Button>
          </div>
        </Card>
      ))}
      <Button variant="primary" disabled={Object.keys(draft).length === 0 || save.isPending || upload.isPending} onClick={() => save.mutate(draft)}>保存推荐卡片</Button>
      {save.isSuccess && <span className="ml-3 text-sm text-green-600">已保存</span>}
      {save.isError && <p role="alert">{errText(save.error, '保存失败')}</p>}
    </div>
  );
}
