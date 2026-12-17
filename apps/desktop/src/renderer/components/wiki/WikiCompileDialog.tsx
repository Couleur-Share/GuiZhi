import { LoadErrorState } from '../ui/LoadErrorState';
import { reportOperationError } from '../../stores/operation-error.store';
import { isWebRuntime } from '../../runtime';
import { translate } from '../../i18n';
import { useCallback, useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { WikiCompileJob, WikiCompilePreview } from '@guizhi/shared/types/wiki-compiler';
import { wikiPreview, wikiModelIdentity, runWikiJob, controlWikiJob } from '../../services/knowledge-ai/wiki-v2';
import { useWikiStore } from '../../stores/wiki.store';
import { Modal } from '../ui/Modal';
import { Checkbox } from '../ui/Checkbox';
import { Button } from '../ui/Button';

const statusLabel = {
  running: { labelKey: 'wiki.compileStatusRunning', fallback: '编译中' }, paused: { labelKey: 'wiki.compileStatusPaused', fallback: '已暂停' },
  cancelled: { labelKey: 'wiki.compileStatusCancelled', fallback: '已取消' }, interrupted: { labelKey: 'wiki.compileStatusInterrupted', fallback: '上次中断' },
  failed: { labelKey: 'wiki.compileStatusFailed', fallback: '部分失败' }, completed: { labelKey: 'wiki.compileStatusCompleted', fallback: '全文完成' },
};
export function WikiCompileDialog() {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false), [busy, setBusy] = useState(false), [error, setError] = useState('');
  const [preview, setPreview] = useState<WikiCompilePreview | null>(null), [selected, setSelected] = useState<string[]>([]);
  const [jobs, setJobs] = useState<WikiCompileJob[]>([]), [filter, setFilter] = useState(''), [limit, setLimit] = useState(50);
  const [notesOnly, setNotesOnly] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [noteItemIds, setNoteItemIds] = useState<string[]>();
  const request = useRef(0);
  const refresh = useCallback(async (notes: boolean, ids?: string[]) => {
    setNoteItemIds(ids);
    const current = ++request.current;
    setLoadError('');
    setPreview(null);
    setSelected([]);
    setNotesOnly(notes);
    setFilter('');
    setLimit(50);
    try {
      const [next, result] = await Promise.all([wikiPreview(ids, notes), window.api.wiki.compiler({ action: 'jobs' })]);
      if (current !== request.current) return;
      if (!result.ok) throw new Error(result.error);
      setPreview(next); setJobs(result.jobs ?? []);
      setSelected(notes && !ids ? [] : next.entries.filter(e => ['ready','upgrade'].includes(e.state)).slice(0, 10).map(e => e.id));
    } catch (e) {
      if (current !== request.current) return;
      setLoadError(String(e));
      reportOperationError('wiki.compileDialog', translate('wiki.compileScopeLoadAction', '读取 Wiki 编译范围'), e);
    }
  }, []);
  useEffect(() => {
    const show = (event: Event) => {
      const ids = (event as CustomEvent<{ noteItemIds?: string[] }>).detail?.noteItemIds;
      setOpen(true);
      setError('');
      void refresh(!!ids, ids);
    };
    window.addEventListener('wiki-compile-preview', show);
    return () => window.removeEventListener('wiki-compile-preview', show);
  }, [refresh]);
  const run = async (job: WikiCompileJob) => {
    setBusy(true); useWikiStore.setState({ isCompiling: true });
    try {
      const final = await runWikiJob(job, next => setJobs(list => [next, ...list.filter(j => j.id !== next.id)]));
      if (final.error) setError(final.error);
    } catch (e) { setError(String(e)); await window.api.wiki.compiler({ action: 'control', id: job.id, status: 'paused' }); }
    finally { setBusy(false); useWikiStore.setState({ isCompiling: false }); await refresh(notesOnly, noteItemIds); await useWikiStore.getState().refresh(); }
  };
  const start = async () => {
    setError('');
    try {
      const result = await window.api.wiki.compiler({ action: 'start', model: wikiModelIdentity(), selected: preview!.entries.filter(e => selected.includes(e.id)), allowUpgrade: true, ...(notesOnly ? { frameNotesOnly: true } : {}) });
      if (!result.ok || !result.job) { if (result.preview) { setPreview(result.preview); setSelected(notesOnly ? [] : result.preview.entries.filter(e => ['ready','upgrade'].includes(e.state)).map(e => e.id)); } throw new Error(result.error || '任务未启动'); }
      await run(result.job);
    } catch (e) { setError(String(e)); }
  };
  const control = async (job: WikiCompileJob, action: 'paused' | 'cancelled' | 'running') => {
    try {
      if (action === 'running') {
        const result = await window.api.wiki.compiler({ action: 'control', id: job.id, status: action });
        if (!result.ok || !result.job) throw new Error(result.error);
        await run(result.job);
      } else { const next = await controlWikiJob(job.id, action); if (next) setJobs(list => list.map(j => j.id === next.id ? next : j)); }
    } catch (e) { setError(String(e)); }
  };
  const chosen = preview?.entries.filter(e => selected.includes(e.id)) ?? [];
  const blocks = chosen.reduce((count, e) => count + e.blocks, 0);
  const requests = chosen.reduce((count, e) => count + e.blocks - e.reusable, 0);
  const visible = preview?.entries.filter(e => e.state !== 'current' && e.title.toLowerCase().includes(filter.toLowerCase())) ?? [];
  return <Modal isOpen={open} onClose={() => setOpen(false)} title={noteItemIds ? t('wiki.noteUpdateTitle') : t('wiki.compileDialog', '全文编译与历史升级')} size="xl">
    <div className="space-y-4 text-sm">
      {noteItemIds ? <p className="font-medium">{t('wiki.noteScope')}</p> : isWebRuntime() && <Checkbox checked={notesOnly} disabled={busy} onChange={checked => { setError(''); void refresh(checked); }} label={t('wiki.compileNotes')} />}
      {notesOnly ? <p className="rounded-lg bg-primary/5 p-3 text-xs leading-5 text-muted-foreground">{t('wiki.compileNotesHint')}</p> : <p>{t('wiki.compileIntro', '历史 Wiki 保持可读。请选择本批资料，确认范围后才调用模型；默认选择 10 条。')}</p>}
      {error ? <p role="alert" className="whitespace-pre-wrap text-destructive">{error}</p> : null}
      {preview ? <>
        <p>{t('wiki.compileCounts', '可执行 {{ready}} · 需复核 {{review}} · 等待重试/继续 {{waiting}} · 待选择升级 {{upgrade}}', { ready: preview.counts.ready, review: preview.counts.review, waiting: preview.counts.waiting, upgrade: preview.counts.upgrade })}</p>
        {!wikiModelIdentity() ? <p>{t('wiki.compileNoModel', '尚未配置 Wiki 模型，请先在 AI 设置中完成配置。')}</p> : null}
        <input className="w-full rounded border border-border bg-background px-3 py-2" aria-label={t('wiki.compileFilter', '筛选编译资料')} placeholder={t('wiki.compileFilterPlaceholder', '按标题筛选资料')} value={filter} onChange={e => { setFilter(e.target.value); setLimit(50); }} />
        <div className="max-h-60 space-y-2 overflow-auto rounded border border-border p-3">
          {notesOnly && !visible.length && !filter && <p className="text-muted-foreground">{t('wiki.compileNotesEmpty')}</p>}
          {visible.slice(0, limit).map(entry => <div key={entry.id}>
            <Checkbox checked={selected.includes(entry.id)} onChange={checked => setSelected(ids => checked ? [...ids, entry.id] : ids.filter(id => id !== entry.id))} disabled={busy || !['ready','upgrade'].includes(entry.state)} label={`${entry.title || t('library.untitled', '无标题')} · ${notesOnly ? t('wiki.compileNoteCount', { count: entry.blocks }) : t('wiki.compileEntryBlocks', '{{count}} 块', { count: entry.blocks })}${entry.reusable ? t(notesOnly ? 'wiki.noteReusable' : 'wiki.compileEntryReusable', { count: entry.reusable }) : ''}`} />
            {entry.reason ? <p className="ml-6 text-xs text-muted-foreground">{entry.reason}</p> : null}
          </div>)}
          {visible.length > limit ? <Button variant="ghost" onClick={() => setLimit(limit + 50)}>{t('wiki.compileShowMore', '显示更多资料')}</Button> : null}
        </div>
        <p>{notesOnly ? t('wiki.compileNotesEstimate', { items: chosen.length, blocks, min: requests, max: requests * 2 }) : t('wiki.compileEstimate', '本批 {{items}} 条 · {{blocks}} 块 · 预计 {{min}}–{{max}} 次模型调用（含至多一次格式纠错）。', { items: chosen.length, blocks, min: requests, max: requests * 2 })}</p>
        <Button disabled={busy || !chosen.length || !wikiModelIdentity()} onClick={() => void start()}>{notesOnly ? t('wiki.compileNoteStart') : t('wiki.compileStart', '开始所选资料')}</Button>
      </> : loadError ? <LoadErrorState message={loadError} onRetry={() => void refresh(notesOnly, noteItemIds)} /> : <p role="status">{t('wiki.compilePreparing', '正在计算编译范围…')}</p>}
      {jobs.length ? <section className="space-y-3 border-t border-border pt-3"><p className="font-medium">{t('wiki.compileJobs', '编译任务')}</p>{jobs.slice(0, 10).map(job => <div key={job.id} className="space-y-2 rounded border border-border p-3">
        <p>{job.id.startsWith('notes:') && t('wiki.compileNoteJob') + ' · '}{job.id.startsWith('notes:') && job.status === 'completed' ? t('wiki.compileNotesDone') : t(statusLabel[job.status].labelKey, statusLabel[job.status].fallback)} · {t('wiki.compileJobProgress', '已完成 {{completed}}/{{total}} 块', { completed: job.completed, total: job.total })}{job.failed ? ` · ${t('wiki.compileJobFailed', '失败 {{count}} 块', { count: job.failed })}` : ''}</p>
        {job.error ? <p className="text-destructive">{job.error}</p> : null}
        {job.status === 'running' ? <div className="flex gap-2"><Button variant="secondary" onClick={() => void control(job, 'paused')}>{t('wiki.compilePause', '暂停后续请求')}</Button><Button variant="ghost" onClick={() => void control(job, 'cancelled')}>{t('wiki.compileCancel', '取消任务')}</Button></div> : job.status !== 'completed' ? <Button variant="secondary" disabled={busy} onClick={() => void control(job, 'running')}>{job.id.startsWith('notes:') ? t('wiki.compileNoteResume') : t('wiki.compileResume', '继续未完成分块')}</Button> : null}
      </div>)}</section> : null}
    </div>
  </Modal>;
}
