import { useState } from 'react';
import { Input } from './primitives';

/// 可搜索的空间选择器：按名称 / 空间 ID 即时过滤，支持清除重选。
/// 后台空间数量级很小（几十个），一次拉全量在本地过滤即可。
export function SpacePicker({
  spaces,
  value,
  onChange,
  loading,
}: {
  spaces: { id: string; name: string }[];
  value: string;
  onChange: (id: string) => void;
  loading?: boolean;
}) {
  const [query, setQuery] = useState('');
  const [open, setOpen] = useState(false);
  const selected = spaces.find((s) => s.id === value);
  const kw = query.trim().toLowerCase();
  const list = (kw
    ? spaces.filter((s) => s.name.toLowerCase().includes(kw) || s.id.toLowerCase().includes(kw))
    : spaces
  ).slice(0, 60);

  const close = () => {
    setOpen(false);
    setQuery('');
  };

  return (
    <div
      className="relative"
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) close();
      }}
    >
      <Input
        value={open ? query : selected ? `${selected.name}（${selected.id}）` : ''}
        placeholder={loading ? '空间列表加载中…' : '输入名称或空间 ID 搜索'}
        autoComplete="off"
        disabled={loading}
        onFocus={() => setOpen(true)}
        onChange={(e) => {
          setQuery(e.target.value);
          setOpen(true);
        }}
      />
      {selected && !open ? (
        <button
          type="button"
          className="absolute right-2 top-1/2 -translate-y-1/2 text-xs text-gray-400 hover:text-gray-600"
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => {
            onChange('');
            setQuery('');
          }}
        >
          清除
        </button>
      ) : null}
      {open ? (
        <div className="absolute z-20 mt-1 max-h-56 w-full overflow-auto rounded-md border border-gray-200 bg-white shadow-lg">
          {list.length === 0 ? (
            <div className="px-3 py-2 text-xs text-gray-400">没有匹配的空间</div>
          ) : (
            list.map((s) => (
              <button
                key={s.id}
                type="button"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => {
                  onChange(s.id);
                  close();
                }}
                className={`block w-full px-3 py-2 text-left text-sm hover:bg-gray-50 ${
                  s.id === value ? 'bg-blue-50 text-blue-700' : ''
                }`}
              >
                <span className="font-medium">{s.name || '（未命名空间）'}</span>
                <span className="ml-2 text-xs text-gray-400">{s.id}</span>
              </button>
            ))
          )}
          {kw && list.length > 0 ? (
            <div className="border-t border-gray-100 px-3 py-1.5 text-xs text-gray-400">
              共 {list.length} 个匹配结果{list.length === 60 ? '（仅显示前 60 个，可继续缩小关键词）' : ''}
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
