import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { endpoints, errorMessage } from '../api/client';
import type { FileCompressFormat, FileEntry, FileUsage } from '../api/types';
import { Button, IconButton } from '../components/Button';
import { EmptyState } from '../components/EmptyState';
import { Field, Select, TextInput } from '../components/Field';
import { Icon } from '../components/Icon';
import { Modal } from '../components/Modal';
import { Table, TBody, TableMessageRow, Td, Th, THead } from '../components/Table';
import { useToast } from '../components/Toast';
import { useI18n } from '../lib/i18n';
import { formatBytes, formatDateTime } from '../lib/format';
import { useAuth } from '../state/auth';

const ARCHIVE_EXTENSIONS = ['.zip', '.tar.gz', '.tgz', '.tar'];

function isArchive(name: string): boolean {
  const lower = name.toLowerCase();
  return ARCHIVE_EXTENSIONS.some((ext) => lower.endsWith(ext));
}

function joinPath(dir: string, name: string): string {
  return dir ? `${dir}/${name}` : name;
}

function baseName(path: string): string {
  const i = path.lastIndexOf('/');
  return i >= 0 ? path.slice(i + 1) : path;
}

function parentOf(path: string): string {
  const i = path.lastIndexOf('/');
  return i >= 0 ? path.slice(0, i) : '';
}

type Dialog =
  | { kind: 'none' }
  | { kind: 'mkdir' }
  | { kind: 'rename'; entry: FileEntry }
  | { kind: 'chmod'; entry: FileEntry }
  | { kind: 'delete'; entry: FileEntry }
  | { kind: 'compress' }
  | { kind: 'extract'; entry: FileEntry }
  | { kind: 'editor'; path: string; isNew: boolean };

export function FilesPage() {
  const toast = useToast();
  const { t } = useI18n();
  const { user } = useAuth();
  const canMutate = user?.role === 'admin' || user?.role === 'operator';

  const [path, setPath] = useState('');
  const [entries, setEntries] = useState<FileEntry[]>([]);
  const [usage, setUsage] = useState<FileUsage | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [hidden, setHidden] = useState(false);
  const [filter, setFilter] = useState('');
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [dialog, setDialog] = useState<Dialog>({ kind: 'none' });
  const [busy, setBusy] = useState(false);

  // Dialog field state (shared across the small forms).
  const [nameInput, setNameInput] = useState('');
  const [modeInput, setModeInput] = useState('0644');
  const [archiveName, setArchiveName] = useState('archive.tar.gz');
  const [archiveFormat, setArchiveFormat] = useState<FileCompressFormat>('tar.gz');
  const [extractDest, setExtractDest] = useState('');

  // Editor state.
  const [editorContent, setEditorContent] = useState('');
  const [editorBinary, setEditorBinary] = useState(false);
  const [editorTruncated, setEditorTruncated] = useState(false);
  const [editorLoading, setEditorLoading] = useState(false);

  const uploadRef = useRef<HTMLInputElement>(null);

  const load = useCallback(
    async (target: string, includeHidden: boolean) => {
      setLoading(true);
      setError(null);
      try {
        const listing = await endpoints.files({ path: target, hidden: includeHidden });
        setEntries(listing.entries);
        setPath(listing.path);
        setSelected(new Set());
        endpoints
          .fileUsage(listing.path)
          .then(setUsage)
          .catch(() => setUsage(null));
      } catch (err) {
        setError(errorMessage(err, t('files.loadFailed')));
        setEntries([]);
      } finally {
        setLoading(false);
      }
    },
    [t],
  );

  useEffect(() => {
    void load(path, hidden);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hidden]);

  const refresh = useCallback(() => void load(path, hidden), [load, path, hidden]);

  const navigate = useCallback(
    (target: string) => {
      setFilter('');
      void load(target, hidden);
    },
    [load, hidden],
  );

  const crumbs = useMemo(() => {
    if (!path) return [];
    const parts = path.split('/');
    return parts.map((name, i) => ({ name, to: parts.slice(0, i + 1).join('/') }));
  }, [path]);

  const visible = useMemo(() => {
    const q = filter.trim().toLowerCase();
    if (!q) return entries;
    return entries.filter((e) => e.name.toLowerCase().includes(q));
  }, [entries, filter]);

  const allSelected = visible.length > 0 && visible.every((e) => selected.has(e.path));

  function toggleSelected(p: string) {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(p)) next.delete(p);
      else next.add(p);
      return next;
    });
  }

  function toggleAll() {
    setSelected(allSelected ? new Set() : new Set(visible.map((e) => e.path)));
  }

  /* ---------------- dialog helpers ---------------- */

  function openMkdir() {
    setNameInput('');
    setDialog({ kind: 'mkdir' });
  }
  function openNewFile() {
    setNameInput('');
    setEditorContent('');
    setEditorBinary(false);
    setEditorTruncated(false);
    setDialog({ kind: 'editor', path: '', isNew: true });
  }
  function openRename(entry: FileEntry) {
    setNameInput(entry.path);
    setDialog({ kind: 'rename', entry });
  }
  function openChmod(entry: FileEntry) {
    setModeInput(entry.mode || '0644');
    setDialog({ kind: 'chmod', entry });
  }
  function openCompress() {
    const paths = selected.size > 0 ? Array.from(selected) : [];
    const stem = paths.length === 1 ? baseName(paths[0]) : 'archive';
    setArchiveFormat('tar.gz');
    setArchiveName(joinPath(path, `${stem}.tar.gz`));
    setDialog({ kind: 'compress' });
  }
  function openExtract(entry: FileEntry) {
    setExtractDest('');
    setDialog({ kind: 'extract', entry });
  }
  function openDelete(entry: FileEntry) {
    setDialog({ kind: 'delete', entry });
  }

  async function openEditor(entry: FileEntry) {
    setDialog({ kind: 'editor', path: entry.path, isNew: false });
    setEditorLoading(true);
    setEditorBinary(false);
    setEditorTruncated(false);
    setEditorContent('');
    try {
      const res = await endpoints.fileContent(entry.path);
      setEditorContent(res.content);
      setEditorBinary(res.binary);
      setEditorTruncated(res.truncated);
    } catch (err) {
      toast.error(t('files.actionFailed'), errorMessage(err));
      setDialog({ kind: 'none' });
    } finally {
      setEditorLoading(false);
    }
  }

  /* ---------------- mutations ---------------- */

  async function submitMkdir() {
    const name = nameInput.trim();
    if (!name) {
      toast.error(t('files.actionFailed'), t('files.pathRequired'));
      return;
    }
    setBusy(true);
    try {
      await endpoints.fileMkdir(joinPath(path, name));
      toast.success(t('files.created'), name);
      setDialog({ kind: 'none' });
      await load(path, hidden);
    } catch (err) {
      toast.error(t('files.actionFailed'), errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function submitRename(entry: FileEntry) {
    const to = nameInput.trim();
    if (!to) return;
    setBusy(true);
    try {
      await endpoints.fileRename(entry.path, to);
      toast.success(t('files.renamed'), to);
      setDialog({ kind: 'none' });
      await load(path, hidden);
    } catch (err) {
      toast.error(t('files.actionFailed'), errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function submitChmod(entry: FileEntry) {
    setBusy(true);
    try {
      await endpoints.fileChmod(entry.path, modeInput.trim());
      toast.success(t('files.modeChanged'), `${entry.name} → ${modeInput.trim()}`);
      setDialog({ kind: 'none' });
      await load(path, hidden);
    } catch (err) {
      toast.error(t('files.actionFailed'), errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function submitDelete(entry: FileEntry) {
    setBusy(true);
    try {
      await endpoints.fileDelete(entry.path, entry.is_dir);
      toast.success(t('files.deleted'), entry.name);
      setDialog({ kind: 'none' });
      await load(path, hidden);
    } catch (err) {
      toast.error(t('files.actionFailed'), errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function submitEditor(target: string) {
    setBusy(true);
    try {
      const res = await endpoints.writeFile(target, editorContent);
      toast.success(res.created ? t('files.created') : t('files.saved'), target);
      setDialog({ kind: 'none' });
      await load(path, hidden);
    } catch (err) {
      toast.error(t('files.saveFailed'), errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function submitCompress() {
    const paths = Array.from(selected);
    if (paths.length === 0) return;
    setBusy(true);
    try {
      await endpoints.fileCompress(paths, archiveName.trim(), archiveFormat);
      toast.success(t('files.compressed'), archiveName.trim());
      setDialog({ kind: 'none' });
      await load(path, hidden);
    } catch (err) {
      toast.error(t('files.actionFailed'), errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function submitExtract(entry: FileEntry) {
    setBusy(true);
    try {
      const res = await endpoints.fileExtract(entry.path, extractDest.trim());
      toast.success(t('files.extracted', { count: res.extracted }), res.dest || entry.name);
      setDialog({ kind: 'none' });
      await load(path, hidden);
    } catch (err) {
      toast.error(t('files.actionFailed'), errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function onUpload(files: FileList | null) {
    if (!files || files.length === 0) return;
    setBusy(true);
    try {
      const res = await endpoints.fileUpload(path, Array.from(files));
      toast.success(t('files.uploaded', { count: res.total }));
      await load(path, hidden);
    } catch (err) {
      toast.error(t('files.actionFailed'), errorMessage(err));
    } finally {
      setBusy(false);
      if (uploadRef.current) uploadRef.current.value = '';
    }
  }

  async function onDownload(entry: FileEntry) {
    try {
      await endpoints.fileDownload(entry.path);
    } catch (err) {
      toast.error(t('files.actionFailed'), errorMessage(err));
    }
  }

  /* ---------------- render ---------------- */

  return (
    <div className="files">
      <div className="files-tiles">
        <div className="files-tile">
          <span className="files-tile__label">{t('files.files')}</span>
          <span className="files-tile__value">{usage ? usage.files : '—'}</span>
        </div>
        <div className="files-tile">
          <span className="files-tile__label">{t('files.dirs')}</span>
          <span className="files-tile__value">{usage ? usage.dirs : '—'}</span>
        </div>
        <div className="files-tile">
          <span className="files-tile__label">{t('files.used')}</span>
          <span className="files-tile__value">{usage ? formatBytes(usage.bytes) : '—'}</span>
        </div>
      </div>

      <div className="card files-card">
        <div className="files-breadcrumb">
          <Button variant="ghost" size="sm" onClick={() => navigate(parentOf(path))} disabled={!path} title={t('files.up')}>
            <Icon name="chevron" size={14} />
            {t('files.up')}
          </Button>
          <nav className="files-crumbs" aria-label={t('files.pathLabel')}>
            <button type="button" className="files-crumb" onClick={() => navigate('')}>
              {t('files.root')}
            </button>
            {crumbs.map((c) => (
              <span key={c.to} className="files-crumb-wrap">
                <span className="files-crumb-sep" aria-hidden="true">
                  /
                </span>
                <button type="button" className="files-crumb" onClick={() => navigate(c.to)}>
                  {c.name}
                </button>
              </span>
            ))}
          </nav>
          <div className="files-toolbar">
            <TextInput
              className="files-search"
              placeholder={t('files.search')}
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              aria-label={t('files.search')}
            />
            <IconButton label={t('files.refresh')} onClick={refresh}>
              <Icon name="refresh" size={16} />
            </IconButton>
            <label className="files-hidden-toggle">
              <input type="checkbox" checked={hidden} onChange={(e) => setHidden(e.target.checked)} />
              {t('files.hidden')}
            </label>
            {canMutate ? (
              <>
                <Button variant="ghost" size="sm" onClick={openMkdir} disabled={busy}>
                  <Icon name="plus" size={14} />
                  {t('files.newFolder')}
                </Button>
                <Button variant="ghost" size="sm" onClick={openNewFile} disabled={busy}>
                  <Icon name="plus" size={14} />
                  {t('files.newFile')}
                </Button>
                <Button
                  variant="primary"
                  size="sm"
                  onClick={() => uploadRef.current?.click()}
                  disabled={busy}
                >
                  {busy ? t('files.uploading') : t('files.upload')}
                </Button>
                <input
                  ref={uploadRef}
                  type="file"
                  multiple
                  hidden
                  onChange={(e) => void onUpload(e.target.files)}
                />
              </>
            ) : null}
          </div>
        </div>

        {!canMutate ? <p className="files-readonly">{t('files.readOnly')}</p> : null}

        {canMutate && selected.size > 0 ? (
          <div className="files-selection">
            <span>{t('files.selected', { count: selected.size })}</span>
            <Button variant="ghost" size="sm" onClick={openCompress} disabled={busy}>
              {t('files.compress')}
            </Button>
            <Button variant="ghost" size="sm" onClick={() => setSelected(new Set())}>
              {t('files.clearSelection')}
            </Button>
          </div>
        ) : null}

        <Table caption={t('files.col.name')}>
          <THead>
            <tr>
              {canMutate ? (
                <Th className="files-col-check">
                  <input
                    type="checkbox"
                    checked={allSelected}
                    onChange={toggleAll}
                    aria-label={t('files.selectAll')}
                  />
                </Th>
              ) : null}
              <Th>{t('files.col.name')}</Th>
              <Th>{t('files.col.size')}</Th>
              <Th>{t('files.col.mode')}</Th>
              <Th>{t('files.col.modified')}</Th>
              <Th>{t('files.col.actions')}</Th>
            </tr>
          </THead>
          <TBody>
            {loading ? (
              <TableMessageRow colSpan={canMutate ? 6 : 5}>
                <span className="spinner" aria-hidden="true" />
              </TableMessageRow>
            ) : error ? (
              <TableMessageRow colSpan={canMutate ? 6 : 5}>
                <EmptyState icon="alert" title={t('files.loadFailed')} description={error} />
              </TableMessageRow>
            ) : visible.length === 0 ? (
              <TableMessageRow colSpan={canMutate ? 6 : 5}>
                <EmptyState
                  icon="files"
                  title={filter ? t('files.noMatches') : t('files.empty')}
                  description={filter ? undefined : t('files.emptyHint')}
                />
              </TableMessageRow>
            ) : (
              visible.map((entry) => (
                <tr key={entry.path}>
                  {canMutate ? (
                    <Td className="files-col-check">
                      <input
                        type="checkbox"
                        checked={selected.has(entry.path)}
                        onChange={() => toggleSelected(entry.path)}
                        aria-label={t('files.selectOne', { name: entry.name })}
                      />
                    </Td>
                  ) : null}
                  <Td>
                    <span className="files-name">
                      <Icon name={entry.is_dir ? 'files' : 'code'} size={15} />
                      {entry.is_dir ? (
                        <button type="button" className="files-link" onClick={() => navigate(entry.path)}>
                          {entry.name}
                        </button>
                      ) : (
                        <span>{entry.name}</span>
                      )}
                    </span>
                  </Td>
                  <Td>{entry.is_dir ? '—' : formatBytes(entry.size)}</Td>
                  <Td>
                    <code className="files-mode">{entry.mode}</code>
                  </Td>
                  <Td>{formatDateTime(entry.mod_time)}</Td>
                  <Td>
                    <div className="files-row-actions">
                      {entry.is_dir ? (
                        <Button variant="ghost" size="sm" onClick={() => navigate(entry.path)}>
                          {t('files.open')}
                        </Button>
                      ) : (
                        <>
                          <Button variant="ghost" size="sm" onClick={() => void openEditor(entry)}>
                            {t('files.edit')}
                          </Button>
                          <Button variant="ghost" size="sm" onClick={() => void onDownload(entry)}>
                            {t('files.download')}
                          </Button>
                        </>
                      )}
                      {entry.is_dir || canMutate ? null : null}
                      {canMutate ? (
                        <>
                          <Button variant="ghost" size="sm" onClick={() => openRename(entry)}>
                            {t('files.rename')}
                          </Button>
                          <Button variant="ghost" size="sm" onClick={() => openChmod(entry)}>
                            {t('files.permissions')}
                          </Button>
                          {!entry.is_dir && isArchive(entry.name) ? (
                            <Button variant="ghost" size="sm" onClick={() => openExtract(entry)}>
                              {t('files.extract')}
                            </Button>
                          ) : null}
                          <Button variant="ghost" size="sm" onClick={() => openDelete(entry)}>
                            {t('files.delete')}
                          </Button>
                        </>
                      ) : null}
                    </div>
                  </Td>
                </tr>
              ))
            )}
          </TBody>
        </Table>
      </div>

      {/* ---- New folder ---- */}
      <Modal
        open={dialog.kind === 'mkdir'}
        title={t('files.newFolderTitle')}
        onClose={() => setDialog({ kind: 'none' })}
        busy={busy}
        size="sm"
        footer={
          <>
            <Button variant="ghost" onClick={() => setDialog({ kind: 'none' })} disabled={busy}>
              {t('common.cancel')}
            </Button>
            <Button variant="primary" onClick={() => void submitMkdir()} disabled={busy}>
              {t('files.newFolder')}
            </Button>
          </>
        }
      >
        <Field label={t('files.folderName')} htmlFor="files-mkdir-name">
          <TextInput
            id="files-mkdir-name"
            value={nameInput}
            onChange={(e) => setNameInput(e.target.value)}
            placeholder="assets"
            autoFocus
          />
        </Field>
      </Modal>

      {/* ---- Rename ---- */}
      <Modal
        open={dialog.kind === 'rename'}
        title={t('files.renameTitle')}
        onClose={() => setDialog({ kind: 'none' })}
        busy={busy}
        size="sm"
        footer={
          <>
            <Button variant="ghost" onClick={() => setDialog({ kind: 'none' })} disabled={busy}>
              {t('common.cancel')}
            </Button>
            <Button
              variant="primary"
              onClick={() => dialog.kind === 'rename' && void submitRename(dialog.entry)}
              disabled={busy}
            >
              {t('files.rename')}
            </Button>
          </>
        }
      >
        <Field label={t('files.renameTo')} htmlFor="files-rename-to">
          <TextInput
            id="files-rename-to"
            value={nameInput}
            onChange={(e) => setNameInput(e.target.value)}
            autoFocus
          />
        </Field>
      </Modal>

      {/* ---- Permissions ---- */}
      <Modal
        open={dialog.kind === 'chmod'}
        title={t('files.permissionsTitle')}
        onClose={() => setDialog({ kind: 'none' })}
        busy={busy}
        size="sm"
        footer={
          <>
            <Button variant="ghost" onClick={() => setDialog({ kind: 'none' })} disabled={busy}>
              {t('common.cancel')}
            </Button>
            <Button
              variant="primary"
              onClick={() => dialog.kind === 'chmod' && void submitChmod(dialog.entry)}
              disabled={busy}
            >
              {t('files.save')}
            </Button>
          </>
        }
      >
        <Field label={t('files.modeLabel')} htmlFor="files-chmod-mode" hint={t('files.modeHint')}>
          <TextInput
            id="files-chmod-mode"
            value={modeInput}
            onChange={(e) => setModeInput(e.target.value)}
            mono
            autoFocus
          />
        </Field>
      </Modal>

      {/* ---- Delete confirm ---- */}
      <Modal
        open={dialog.kind === 'delete'}
        title={t('files.delete')}
        onClose={() => setDialog({ kind: 'none' })}
        busy={busy}
        size="sm"
        footer={
          <>
            <Button variant="ghost" onClick={() => setDialog({ kind: 'none' })} disabled={busy}>
              {t('common.cancel')}
            </Button>
            <Button
              variant="danger"
              onClick={() => dialog.kind === 'delete' && void submitDelete(dialog.entry)}
              disabled={busy}
            >
              {t('files.delete')}
            </Button>
          </>
        }
      >
        <p>
          {dialog.kind === 'delete'
            ? dialog.entry.is_dir
              ? t('files.deleteConfirmDir', { name: dialog.entry.name })
              : t('files.deleteConfirmFile', { name: dialog.entry.name })
            : ''}
        </p>
      </Modal>

      {/* ---- Compress ---- */}
      <Modal
        open={dialog.kind === 'compress'}
        title={t('files.compressTitle')}
        description={t('files.archiveHint')}
        onClose={() => setDialog({ kind: 'none' })}
        busy={busy}
        size="sm"
        footer={
          <>
            <Button variant="ghost" onClick={() => setDialog({ kind: 'none' })} disabled={busy}>
              {t('common.cancel')}
            </Button>
            <Button variant="primary" onClick={() => void submitCompress()} disabled={busy}>
              {t('files.compress')}
            </Button>
          </>
        }
      >
        <Field label={t('files.archiveName')} htmlFor="files-archive-name">
          <TextInput
            id="files-archive-name"
            value={archiveName}
            onChange={(e) => setArchiveName(e.target.value)}
            mono
            autoFocus
          />
        </Field>
        <Field label={t('files.archiveFormat')} htmlFor="files-archive-format">
          <Select
            id="files-archive-format"
            value={archiveFormat}
            onChange={(e) => {
              const fmt = e.target.value as FileCompressFormat;
              setArchiveFormat(fmt);
              setArchiveName((prev) => prev.replace(/\.(tar\.gz|zip)$/i, `.${fmt}`));
            }}
            options={[
              { value: 'tar.gz', label: 'tar.gz' },
              { value: 'zip', label: 'zip' },
            ]}
          />
        </Field>
      </Modal>

      {/* ---- Extract ---- */}
      <Modal
        open={dialog.kind === 'extract'}
        title={t('files.extractTitle')}
        description={t('files.extractHint')}
        onClose={() => setDialog({ kind: 'none' })}
        busy={busy}
        size="sm"
        footer={
          <>
            <Button variant="ghost" onClick={() => setDialog({ kind: 'none' })} disabled={busy}>
              {t('common.cancel')}
            </Button>
            <Button
              variant="primary"
              onClick={() => dialog.kind === 'extract' && void submitExtract(dialog.entry)}
              disabled={busy}
            >
              {t('files.extract')}
            </Button>
          </>
        }
      >
        <Field label={t('files.extractDest')} htmlFor="files-extract-dest">
          <TextInput
            id="files-extract-dest"
            value={extractDest}
            onChange={(e) => setExtractDest(e.target.value)}
            placeholder={path}
            mono
            autoFocus
          />
        </Field>
      </Modal>

      {/* ---- Editor ---- */}
      <Modal
        open={dialog.kind === 'editor'}
        title={
          dialog.kind === 'editor'
            ? dialog.isNew
              ? t('files.editorNew')
              : t('files.editorTitle', { path: dialog.path })
            : ''
        }
        onClose={() => setDialog({ kind: 'none' })}
        busy={busy}
        footer={
          <>
            <Button variant="ghost" onClick={() => setDialog({ kind: 'none' })} disabled={busy}>
              {t('common.cancel')}
            </Button>
            {dialog.kind === 'editor' ? (
              <Button
                variant="primary"
                disabled={busy || editorBinary || editorTruncated || editorLoading}
                onClick={() => {
                  if (dialog.kind !== 'editor') return;
                  const target = dialog.isNew ? joinPath(path, nameInput.trim()) : dialog.path;
                  if (!target) {
                    toast.error(t('files.saveFailed'), t('files.pathRequired'));
                    return;
                  }
                  void submitEditor(target);
                }}
              >
                {busy ? t('files.saving') : t('files.save')}
              </Button>
            ) : null}
          </>
        }
      >
        {dialog.kind === 'editor' && dialog.isNew ? (
          <Field label={t('files.pathLabel')} htmlFor="files-new-path" hint={t('files.pathHint')}>
            <TextInput
              id="files-new-path"
              value={nameInput}
              onChange={(e) => setNameInput(e.target.value)}
              placeholder="site/index.html"
              mono
              autoFocus
            />
          </Field>
        ) : null}
        {editorBinary ? <p className="files-warning">{t('files.binaryWarning')}</p> : null}
        {editorTruncated ? <p className="files-warning">{t('files.truncatedWarning')}</p> : null}
        {editorLoading ? (
          <span className="spinner" aria-hidden="true" />
        ) : (
          <textarea
            className="files-editor"
            value={editorContent}
            onChange={(e) => setEditorContent(e.target.value)}
            spellCheck={false}
            rows={18}
            disabled={editorBinary || editorTruncated}
            aria-label={t('files.editorTitle', { path: dialog.kind === 'editor' ? dialog.path : '' })}
          />
        )}
      </Modal>
    </div>
  );
}
