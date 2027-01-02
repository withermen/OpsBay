import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { endpoints, errorMessage } from '../api/client';
import type {
  CronJob,
  CronJobPayload,
  CronRun,
  CronRunStatus,
  CronSummary,
  CronValidateResponse,
} from '../api/types';
import { Badge, type BadgeTone } from '../components/Badge';
import { Button } from '../components/Button';
import { EmptyState } from '../components/EmptyState';
import { Field, Select, Switch, TextInput } from '../components/Field';
import { Icon } from '../components/Icon';
import { Modal } from '../components/Modal';
import { Table, TBody, TableMessageRow, Td, Th, THead } from '../components/Table';
import { useToast } from '../components/Toast';
import { useI18n } from '../lib/i18n';
import { formatDateTime } from '../lib/format';
import { useAuth } from '../state/auth';

const PAGE_SIZE = 10;

const EMPTY_SUMMARY: CronSummary = {
  total_jobs: 0,
  enabled_jobs: 0,
  total_runs: 0,
  failed_runs: 0,
  next_run_at: null,
};

/** Preset expressions offered in the visual builder. */
const PRESETS: Array<{ expr: string; key: 'cron.preset.everyMinute' | 'cron.preset.every5' | 'cron.preset.hourly' | 'cron.preset.daily3' | 'cron.preset.weekly' | 'cron.preset.monthly' }> = [
  { expr: '* * * * *', key: 'cron.preset.everyMinute' },
  { expr: '*/5 * * * *', key: 'cron.preset.every5' },
  { expr: '0 * * * *', key: 'cron.preset.hourly' },
  { expr: '0 3 * * *', key: 'cron.preset.daily3' },
  { expr: '0 0 * * 0', key: 'cron.preset.weekly' },
  { expr: '0 0 1 * *', key: 'cron.preset.monthly' },
];

const MINUTE_OPTIONS = ['*', '0', '*/5', '*/10', '*/15', '*/30'];
const HOUR_OPTIONS = ['*', '0', '3', '6', '12', '*/2', '*/6'];
const DOM_OPTIONS = ['*', '1', '15', '1,15'];
const MONTH_OPTIONS = ['*', '1', '6', '12'];
const DOW_OPTIONS = ['*', '0', '1', '1-5', '6'];

/** Static label keys — `t()` is typed to the dictionary key union. */
const STATUS_LABEL: Record<string, 'cron.status.success' | 'cron.status.failed' | 'cron.status.timeout' | 'cron.status.never'> = {
  success: 'cron.status.success',
  failed: 'cron.status.failed',
  timeout: 'cron.status.timeout',
  '': 'cron.status.never',
};

const TRIGGER_LABEL: Record<string, 'cron.trigger.schedule' | 'cron.trigger.manual'> = {
  schedule: 'cron.trigger.schedule',
  manual: 'cron.trigger.manual',
};

function statusTone(status: CronRunStatus): BadgeTone {
  switch (status) {
    case 'success':
      return 'success';
    case 'failed':
      return 'danger';
    case 'timeout':
      return 'warning';
    default:
      return 'neutral';
  }
}

interface FormState {
  id: string | null;
  name: string;
  description: string;
  schedule: string;
  command: string;
  workingDir: string;
  timeout: string;
  enabled: boolean;
}

const EMPTY_FORM: FormState = {
  id: null,
  name: '',
  description: '',
  schedule: '0 3 * * *',
  command: '',
  workingDir: '',
  timeout: '60',
  enabled: true,
};

/** Splits a 5-field expression into its fields (padded so the builder never breaks). */
function splitSchedule(expr: string): [string, string, string, string, string] {
  const parts = expr.trim().split(/\s+/);
  while (parts.length < 5) parts.push('*');
  return [parts[0], parts[1], parts[2], parts[3], parts[4]];
}

export function CronPage() {
  const toast = useToast();
  const { t } = useI18n();
  const { user } = useAuth();
  const canMutate = user?.role === 'admin' || user?.role === 'operator';

  const [jobs, setJobs] = useState<CronJob[]>([]);
  const [summary, setSummary] = useState<CronSummary>(EMPTY_SUMMARY);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [busyId, setBusyId] = useState<string | null>(null);

  const [formOpen, setFormOpen] = useState(false);
  const [form, setForm] = useState<FormState>(EMPTY_FORM);
  const [saving, setSaving] = useState(false);
  const [validation, setValidation] = useState<CronValidateResponse | null>(null);
  const [validating, setValidating] = useState(false);

  const [runs, setRuns] = useState<CronRun[]>([]);
  const [runTotal, setRunTotal] = useState(0);
  const [runOffset, setRunOffset] = useState(0);
  const [runLoading, setRunLoading] = useState(true);
  const [runError, setRunError] = useState<string | null>(null);
  const [jobFilter, setJobFilter] = useState('');
  const [statusFilter, setStatusFilter] = useState('');
  const [openRunId, setOpenRunId] = useState<string | null>(null);

  const load = useCallback(async (signal?: AbortSignal) => {
    setLoading(true);
    setError(null);
    try {
      const [jobRes, sum] = await Promise.all([
        endpoints.cronJobs(signal),
        endpoints.cronSummary(signal),
      ]);
      setJobs(jobRes.items ?? []);
      setSummary(sum);
    } catch (err) {
      if ((err as { name?: string }).name === 'AbortError') return;
      setError(errorMessage(err));
    } finally {
      setLoading(false);
    }
  }, []);

  const loadRuns = useCallback(
    async (offset: number, jobId: string, status: string, signal?: AbortSignal) => {
      setRunLoading(true);
      setRunError(null);
      try {
        const res = await endpoints.cronRuns(
          {
            job_id: jobId || undefined,
            status: status || undefined,
            limit: PAGE_SIZE,
            offset,
          },
          signal,
        );
        setRuns(res.items ?? []);
        setRunTotal(res.total ?? 0);
      } catch (err) {
        if ((err as { name?: string }).name === 'AbortError') return;
        setRunError(errorMessage(err));
      } finally {
        setRunLoading(false);
      }
    },
    [],
  );

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  useEffect(() => {
    const controller = new AbortController();
    void loadRuns(runOffset, jobFilter, statusFilter, controller.signal);
    return () => controller.abort();
  }, [loadRuns, runOffset, jobFilter, statusFilter]);

  // Debounced live schedule validation.
  const validateTimer = useRef<number | null>(null);
  useEffect(() => {
    if (!formOpen) return;
    const schedule = form.schedule.trim();
    if (!schedule) {
      setValidation(null);
      return;
    }
    setValidating(true);
    if (validateTimer.current !== null) window.clearTimeout(validateTimer.current);
    validateTimer.current = window.setTimeout(() => {
      endpoints
        .validateCron(schedule)
        .then((res) => setValidation(res))
        .catch(() => setValidation(null))
        .finally(() => setValidating(false));
    }, 400);
    return () => {
      if (validateTimer.current !== null) window.clearTimeout(validateTimer.current);
    };
  }, [form.schedule, formOpen]);

  const jobOptions = useMemo(
    () => [
      { value: '', label: t('cron.allJobs') },
      ...jobs.map((j) => ({ value: j.id, label: j.name })),
    ],
    [jobs, t],
  );

  const statusOptions = useMemo(
    () => [
      { value: '', label: t('cron.allStatuses') },
      { value: 'success', label: t('cron.status.success') },
      { value: 'failed', label: t('cron.status.failed') },
      { value: 'timeout', label: t('cron.status.timeout') },
    ],
    [t],
  );

  const openCreate = () => {
    setForm(EMPTY_FORM);
    setValidation(null);
    setFormOpen(true);
  };

  const openEdit = (job: CronJob) => {
    setForm({
      id: job.id,
      name: job.name,
      description: job.description,
      schedule: job.schedule,
      command: job.command,
      workingDir: job.working_dir,
      timeout: String(job.timeout_seconds),
      enabled: job.enabled,
    });
    setValidation(null);
    setFormOpen(true);
  };

  const setField = <K extends keyof FormState>(key: K, value: FormState[K]) => {
    setForm((prev) => ({ ...prev, [key]: value }));
  };

  const setScheduleField = (index: number, value: string) => {
    const parts = splitSchedule(form.schedule);
    parts[index] = value;
    setField('schedule', parts.join(' '));
  };

  const submit = async () => {
    const timeout = Number.parseInt(form.timeout, 10);
    const payload: CronJobPayload = {
      name: form.name.trim(),
      description: form.description.trim(),
      schedule: form.schedule.trim(),
      command: form.command.trim(),
      working_dir: form.workingDir.trim(),
      timeout_seconds: Number.isFinite(timeout) && timeout > 0 ? timeout : 60,
      enabled: form.enabled,
    };
    setSaving(true);
    try {
      if (form.id) {
        await endpoints.updateCronJob(form.id, payload);
        toast.success(t('cron.updated'), payload.name);
      } else {
        await endpoints.createCronJob(payload);
        toast.success(t('cron.created'), payload.name);
      }
      setFormOpen(false);
      await load();
    } catch (err) {
      toast.error(form.id ? t('cron.updateFailed') : t('cron.createFailed'), errorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  const toggleEnabled = async (job: CronJob) => {
    setBusyId(job.id);
    try {
      const res = await endpoints.updateCronJob(job.id, { enabled: !job.enabled });
      setJobs((prev) => prev.map((j) => (j.id === job.id ? res.job : j)));
      toast.success(res.job.enabled ? t('cron.enabledToast') : t('cron.disabledToast'), job.name);
      endpoints.cronSummary().then(setSummary).catch(() => undefined);
    } catch (err) {
      toast.error(t('cron.toggleFailed'), errorMessage(err));
    } finally {
      setBusyId(null);
    }
  };

  const runNow = async (job: CronJob) => {
    setBusyId(job.id);
    try {
      const res = await endpoints.runCronJob(job.id);
      toast.success(t('cron.runSuccess'), `${job.name} · ${t(STATUS_LABEL[res.run.status])}`);
      setOpenRunId(res.run.id);
      setRunOffset(0);
      await Promise.all([load(), loadRuns(0, jobFilter, statusFilter)]);
    } catch (err) {
      toast.error(t('cron.runFailed'), errorMessage(err));
    } finally {
      setBusyId(null);
    }
  };

  const removeJob = async (job: CronJob) => {
    if (!window.confirm(t('cron.deleteConfirm', { name: job.name }))) return;
    setBusyId(job.id);
    try {
      await endpoints.deleteCronJob(job.id);
      toast.success(t('cron.deleted'), job.name);
      await Promise.all([load(), loadRuns(runOffset, jobFilter, statusFilter)]);
    } catch (err) {
      toast.error(t('cron.deleteFailed'), errorMessage(err));
    } finally {
      setBusyId(null);
    }
  };

  const tiles: Array<{ label: string; value: string; tone: BadgeTone }> = [
    { label: t('cron.stat.total'), value: String(summary.total_jobs), tone: 'neutral' },
    { label: t('cron.stat.enabled'), value: String(summary.enabled_jobs), tone: 'success' },
    { label: t('cron.stat.runs'), value: String(summary.total_runs), tone: 'neutral' },
    { label: t('cron.stat.failed'), value: String(summary.failed_runs), tone: summary.failed_runs > 0 ? 'danger' : 'neutral' },
    {
      label: t('cron.stat.next'),
      value: summary.next_run_at ? formatDateTime(summary.next_run_at) : t('cron.never'),
      tone: 'info',
    },
  ];

  const scheduleFields = splitSchedule(form.schedule);

  return (
    <>
      <div className="page-head">
        <div>
          <h1 className="page-head__title">{t('cron.title')}</h1>
          <p className="page-head__desc">{t('cron.subtitle')}</p>
        </div>
        <div className="page-head__actions">
          <Button icon={<Icon name="refresh" size={14} />} onClick={() => void load()} loading={loading}>
            {t('common.refresh')}
          </Button>
          {canMutate ? (
            <Button variant="primary" icon={<Icon name="plus" size={15} />} onClick={openCreate}>
              {t('cron.newJob')}
            </Button>
          ) : null}
        </div>
      </div>

      {error ? (
        <div className="alert" role="alert" style={{ marginBottom: 14 }}>
          <span className="alert__icon" aria-hidden="true">
            <Icon name="alert" size={15} />
          </span>
          <span>{error}</span>
        </div>
      ) : null}

      <div className="cron-tiles">
        {tiles.map((tile) => (
          <div key={tile.label} className="cron-tile">
            <span className="cron-tile__label">{tile.label}</span>
            <span className={`cron-tile__value cron-tile__value--${tile.tone}`}>{tile.value}</span>
          </div>
        ))}
      </div>

      <section className="card">
        <div className="card__head">
          <div>
            <h2 className="card__title">{t('cron.jobs')}</h2>
          </div>
        </div>
        <div className="card__body card__body--flush">
          <Table caption={t('cron.jobs')}>
            <THead>
              <tr>
                <Th>{t('cron.name')}</Th>
                <Th>{t('cron.schedule')}</Th>
                <Th>{t('cron.command')}</Th>
                <Th>{t('cron.status')}</Th>
                <Th>{t('cron.lastRun')}</Th>
                <Th>{t('cron.nextRun')}</Th>
                <Th className="cell-right">{t('cron.runs')}</Th>
                <Th className="cell-right">{t('common.actions')}</Th>
              </tr>
            </THead>
            <TBody>
              {jobs.length === 0 ? (
                <TableMessageRow colSpan={8}>
                  <EmptyState
                    icon="processes"
                    title={loading ? t('common.loading') : t('cron.noJobs')}
                    description={t('cron.noJobsDesc')}
                  />
                </TableMessageRow>
              ) : (
                jobs.map((job) => (
                  <tr key={job.id}>
                    <Td>
                      <span className="table__name">{job.name}</span>
                      {job.description ? (
                        <span className="cell-muted cron-desc">{job.description}</span>
                      ) : null}
                    </Td>
                    <Td>
                      <code className="mono cron-schedule">{job.schedule}</code>
                    </Td>
                    <Td>
                      <code className="mono cron-command" title={job.command}>
                        {job.command}
                      </code>
                    </Td>
                    <Td>
                      <Badge tone={statusTone(job.last_status)} dot>
                        {t(STATUS_LABEL[job.last_status] ?? 'cron.status.never')}
                      </Badge>
                    </Td>
                    <Td>
                      <span className="cell-muted">
                        {job.last_run_at ? formatDateTime(job.last_run_at) : t('cron.neverRun')}
                      </span>
                    </Td>
                    <Td>
                      <span className="cell-muted">
                        {job.enabled && job.next_run_at ? formatDateTime(job.next_run_at) : t('cron.never')}
                      </span>
                    </Td>
                    <Td className="cell-right">
                      <span className="mono">
                        {job.run_count}
                        {job.fail_count > 0 ? ` / ${job.fail_count}` : ''}
                      </span>
                    </Td>
                    <Td className="cell-right">
                      {canMutate ? (
                        <div className="cron-actions">
                          <button
                            type="button"
                            className={`autorenew-toggle${job.enabled ? ' is-on' : ''}`}
                            aria-pressed={job.enabled}
                            disabled={busyId === job.id}
                            title={job.enabled ? t('cron.disable') : t('cron.enable')}
                            onClick={() => void toggleEnabled(job)}
                          >
                            {job.enabled ? t('cron.enable') : t('cron.disable')}
                          </button>
                          <Button
                            size="sm"
                            loading={busyId === job.id}
                            onClick={() => void runNow(job)}
                          >
                            {busyId === job.id ? t('cron.running') : t('cron.runNow')}
                          </Button>
                          <Button size="sm" onClick={() => openEdit(job)}>
                            {t('common.edit')}
                          </Button>
                          <Button size="sm" variant="danger" onClick={() => void removeJob(job)}>
                            {t('common.delete')}
                          </Button>
                        </div>
                      ) : (
                        <span className="cell-muted">—</span>
                      )}
                    </Td>
                  </tr>
                ))
              )}
            </TBody>
          </Table>
        </div>
      </section>

      <section className="card">
        <div className="card__head">
          <div>
            <h2 className="card__title">{t('cron.history')}</h2>
            <p className="card__hint">{t('cron.historyDesc')}</p>
          </div>
          <div className="cron-filters">
            <Select
              aria-label={t('cron.job')}
              options={jobOptions}
              value={jobFilter}
              onChange={(event) => {
                setJobFilter(event.target.value);
                setRunOffset(0);
              }}
            />
            <Select
              aria-label={t('cron.status')}
              options={statusOptions}
              value={statusFilter}
              onChange={(event) => {
                setStatusFilter(event.target.value);
                setRunOffset(0);
              }}
            />
            <Button
              icon={<Icon name="refresh" size={14} />}
              onClick={() => void loadRuns(runOffset, jobFilter, statusFilter)}
              loading={runLoading}
            >
              {t('common.refresh')}
            </Button>
          </div>
        </div>
        <div className="card__body card__body--flush">
          {runError ? (
            <div className="alert" role="alert" style={{ margin: 14 }}>
              <span className="alert__icon" aria-hidden="true">
                <Icon name="alert" size={15} />
              </span>
              <span>{runError}</span>
            </div>
          ) : (
            <Table caption={t('cron.history')}>
              <THead>
                <tr>
                  <Th>{t('cron.job')}</Th>
                  <Th>{t('cron.trigger')}</Th>
                  <Th>{t('cron.status')}</Th>
                  <Th className="cell-right">{t('cron.exitCode')}</Th>
                  <Th>{t('cron.started')}</Th>
                  <Th className="cell-right">{t('cron.duration')}</Th>
                </tr>
              </THead>
              <TBody>
                {runs.length === 0 ? (
                  <TableMessageRow colSpan={6}>
                    <EmptyState
                      icon="processes"
                      title={runLoading ? t('common.loading') : t('cron.noRuns')}
                      description={t('cron.noRunsDesc')}
                    />
                  </TableMessageRow>
                ) : (
                  runs.map((run) => (
                    <RunRows
                      key={run.id}
                      run={run}
                      open={openRunId === run.id}
                      onToggle={() => setOpenRunId((prev) => (prev === run.id ? null : run.id))}
                    />
                  ))
                )}
              </TBody>
            </Table>
          )}
        </div>
        {runTotal > PAGE_SIZE ? (
          <div className="pager">
            <span className="pager__info">
              {t('cron.showing', {
                from: runOffset + 1,
                to: Math.min(runOffset + PAGE_SIZE, runTotal),
                total: runTotal,
              })}
            </span>
            <div className="pager__actions">
              <Button
                disabled={runOffset === 0 || runLoading}
                onClick={() => setRunOffset((prev) => Math.max(0, prev - PAGE_SIZE))}
              >
                {t('cron.prev')}
              </Button>
              <Button
                disabled={runOffset + PAGE_SIZE >= runTotal || runLoading}
                onClick={() => setRunOffset((prev) => prev + PAGE_SIZE)}
              >
                {t('cron.next')}
              </Button>
            </div>
          </div>
        ) : null}
      </section>

      <Modal
        open={formOpen}
        title={form.id ? t('cron.editJob') : t('cron.newJob')}
        onClose={() => setFormOpen(false)}
        busy={saving}
        footer={
          <>
            <Button onClick={() => setFormOpen(false)} disabled={saving}>
              {t('common.cancel')}
            </Button>
            <Button variant="primary" loading={saving} onClick={() => void submit()}>
              {form.id ? t('cron.save') : t('cron.create')}
            </Button>
          </>
        }
      >
        <form
          className="cron-form"
          onSubmit={(event) => {
            event.preventDefault();
            void submit();
          }}
        >
          <Field label={t('cron.name')} htmlFor="cron-name">
            <TextInput
              id="cron-name"
              placeholder={t('cron.namePh')}
              value={form.name}
              onChange={(event) => setField('name', event.target.value)}
              autoComplete="off"
            />
          </Field>

          <Field label={t('cron.description')} htmlFor="cron-desc">
            <TextInput
              id="cron-desc"
              placeholder={t('cron.descriptionPh')}
              value={form.description}
              onChange={(event) => setField('description', event.target.value)}
              autoComplete="off"
            />
          </Field>

          <Field
            label={t('cron.schedule')}
            htmlFor="cron-schedule"
            error={validation && !validation.valid ? validation.error : undefined}
            hint={
              validating
                ? t('cron.scheduleChecking')
                : validation?.valid
                  ? `${t('cron.scheduleValid')} · ${t('cron.nextRuns')}: ${validation.next_runs
                      .slice(0, 3)
                      .map((iso) => formatDateTime(iso))
                      .join(' · ')}`
                  : undefined
            }
          >
            <TextInput
              id="cron-schedule"
              mono
              placeholder={t('cron.schedulePh')}
              value={form.schedule}
              onChange={(event) => setField('schedule', event.target.value)}
              autoComplete="off"
              invalid={Boolean(validation && !validation.valid)}
            />
          </Field>

          <div className="cron-builder">
            <span className="cron-builder__label">{t('cron.presets')}</span>
            <div className="cron-builder__presets">
              {PRESETS.map((preset) => (
                <button
                  key={preset.expr}
                  type="button"
                  className={`cron-chip${form.schedule.trim() === preset.expr ? ' is-active' : ''}`}
                  onClick={() => setField('schedule', preset.expr)}
                >
                  {t(preset.key)}
                </button>
              ))}
            </div>
            <span className="cron-builder__label">{t('cron.builder')}</span>
            <div className="cron-builder__fields">
              <BuilderSelect
                label={t('cron.minute')}
                options={MINUTE_OPTIONS}
                value={scheduleFields[0]}
                onChange={(v) => setScheduleField(0, v)}
              />
              <BuilderSelect
                label={t('cron.hour')}
                options={HOUR_OPTIONS}
                value={scheduleFields[1]}
                onChange={(v) => setScheduleField(1, v)}
              />
              <BuilderSelect
                label={t('cron.dayOfMonth')}
                options={DOM_OPTIONS}
                value={scheduleFields[2]}
                onChange={(v) => setScheduleField(2, v)}
              />
              <BuilderSelect
                label={t('cron.month')}
                options={MONTH_OPTIONS}
                value={scheduleFields[3]}
                onChange={(v) => setScheduleField(3, v)}
              />
              <BuilderSelect
                label={t('cron.dayOfWeek')}
                options={DOW_OPTIONS}
                value={scheduleFields[4]}
                onChange={(v) => setScheduleField(4, v)}
              />
            </div>
          </div>

          <Field label={t('cron.command')} htmlFor="cron-command">
            <textarea
              id="cron-command"
              className="input input--mono cert-textarea"
              rows={3}
              spellCheck={false}
              placeholder={t('cron.commandPh')}
              value={form.command}
              onChange={(event) => setField('command', event.target.value)}
            />
          </Field>

          <Field label={t('cron.workingDir')} htmlFor="cron-workdir">
            <TextInput
              id="cron-workdir"
              mono
              placeholder={t('cron.workingDirPh')}
              value={form.workingDir}
              onChange={(event) => setField('workingDir', event.target.value)}
              autoComplete="off"
            />
          </Field>

          <Field label={t('cron.timeout')} htmlFor="cron-timeout">
            <TextInput
              id="cron-timeout"
              type="number"
              min={1}
              max={3600}
              value={form.timeout}
              onChange={(event) => setField('timeout', event.target.value)}
            />
          </Field>

          <Switch
            id="cron-enabled"
            checked={form.enabled}
            onChange={(checked) => setField('enabled', checked)}
            label={t('cron.enabled')}
          />
        </form>
      </Modal>
    </>
  );
}

/** One run row plus its expandable stdout/stderr panel. */
function RunRows({ run, open, onToggle }: { run: CronRun; open: boolean; onToggle: () => void }) {
  const { t } = useI18n();
  return (
    <>
      <tr className="cron-run-row" onClick={onToggle}>
        <Td>
          <span className="table__name">{run.job_name}</span>
        </Td>
        <Td>
          <span className="cell-muted">{t(TRIGGER_LABEL[run.trigger] ?? 'cron.trigger.manual')}</span>
        </Td>
        <Td>
          <Badge tone={statusTone(run.status)} dot>
            {t(STATUS_LABEL[run.status] ?? 'cron.status.never')}
          </Badge>
        </Td>
        <Td className="cell-right">
          <span className="mono">{run.exit_code}</span>
        </Td>
        <Td>
          <span className="cell-muted">{formatDateTime(run.started_at)}</span>
        </Td>
        <Td className="cell-right">
          <span className="mono">{t('cron.ms', { value: run.duration_ms })}</span>
        </Td>
      </tr>
      {open ? (
        <tr className="cron-output-row">
          <Td colSpan={6}>
            <div className="cron-output">
              <div className="cron-output__block">
                <span className="cron-output__label">{t('cron.stdout')}</span>
                <pre className="mono cron-output__pre">{run.stdout || t('cron.noOutput')}</pre>
              </div>
              <div className="cron-output__block">
                <span className="cron-output__label">{t('cron.stderr')}</span>
                <pre className="mono cron-output__pre">{run.stderr || t('cron.noOutput')}</pre>
              </div>
              {run.truncated ? <p className="cron-output__note">{t('cron.truncated')}</p> : null}
            </div>
          </Td>
        </tr>
      ) : null}
    </>
  );
}

function BuilderSelect({
  label,
  options,
  value,
  onChange,
}: {
  label: string;
  options: string[];
  value: string;
  onChange: (value: string) => void;
}) {
  const { t } = useI18n();
  const all = options.includes(value) ? options : [value, ...options];
  return (
    <label className="cron-builder__field">
      <span className="cron-builder__field-label">{label}</span>
      <select
        className="input cron-builder__select"
        value={value}
        onChange={(event) => onChange(event.target.value)}
      >
        {all.map((opt) => (
          <option key={opt} value={opt}>
            {opt === '*' ? t('cron.any') : opt}
          </option>
        ))}
      </select>
    </label>
  );
}
