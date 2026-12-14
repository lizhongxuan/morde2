import { useMemo, useState } from 'react';

type Mark = 'pinned' | 'archived';
type Marks = Map<string, Mark>;

function readMarks(key: string): Marks {
  const marks: Marks = new Map();
  try {
    const entries: unknown = JSON.parse(localStorage.getItem(key) ?? '[]');
    if (Array.isArray(entries)) {
      for (const entry of entries) {
        if (Array.isArray(entry) && typeof entry[0] === 'string' && (entry[1] === 'pinned' || entry[1] === 'archived')) marks.set(entry[0], entry[1]);
      }
    }
  } catch { /* Local storage may be disabled. */ }
  return marks;
}

// Local presentation only. Never save titles, transcripts or server state.
export function useConversationLayout(scope: string, botID: string) {
  const key = JSON.stringify(['morde:conversation-layout:v1', scope, botID]);
  const [saved, setSaved] = useState<{ key: string; marks: Marks } | null>(null);
  const [archiveScope, setArchiveScope] = useState('');
  const archived = archiveScope === key;
  const marks = useMemo(() => saved?.key === key ? saved.marks : readMarks(key), [key, saved]);
  const showArchive = (next: boolean) => setArchiveScope(next ? key : '');
  const toggle = (id: string, mark: Mark) => {
    if (!scope || !botID || !id) return false;
    const next = readMarks(key);
    if (next.get(id) === mark) next.delete(id);
    else next.set(id, mark);
    try {
      if (next.size) localStorage.setItem(key, JSON.stringify([...next]));
      else localStorage.removeItem(key);
    } catch { return false; }
    setSaved({ key, marks: next });
    return true;
  };
  return { archived, showArchive, marks, toggle };
}
