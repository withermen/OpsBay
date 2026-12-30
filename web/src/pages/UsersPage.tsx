import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { endpoints, errorMessage } from '../api/client';
import type { CreateUserPayload, Role, User } from '../api/types';
import { Badge, type BadgeTone } from '../components/Badge';
import { Button } from '../components/Button';
import { EmptyState } from '../components/EmptyState';
import { Field, Select, TextInput } from '../components/Field';
import { Icon } from '../components/Icon';
import { Modal } from '../components/Modal';
import { Table, TBody, Td, Th, THead, TableMessageRow } from '../components/Table';
import { useToast } from '../components/Toast';
import { formatDate, isValidEmail, isValidUsername } from '../lib/format';
import { useI18n } from '../lib/i18n';

const ROLE_OPTIONS: Array<{ value: Role; label: string }> = [
  { value: 'admin', label: 'Admin — full access' },
  { value: 'operator', label: 'Operator — manage domains' },
  { value: 'viewer', label: 'Viewer — read only' },
];

function roleTone(role: string): BadgeTone {
  if (role === 'admin') return 'danger';
  if (role === 'operator') return 'info';
  return 'neutral';
}

interface CreateForm {
  username: string;
  email: string;
  password: string;
  role: Role;
}

type Errors = Partial<Record<keyof CreateForm, string>>;

const EMPTY_FORM: CreateForm = { username: '', email: '', password: '', role: 'operator' };

export function UsersPage() {
  const { t } = useI18n();
  const toast = useToast();
  const [users, setUsers] = useState<User[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [modalOpen, setModalOpen] = useState(false);
  const [form, setForm] = useState<CreateForm>(EMPTY_FORM);
  const [errors, setErrors] = useState<Errors>({});
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const res = await endpoints.users(signal);
      setUsers(res.items ?? []);
      setError(null);
    } catch (err) {
      if (err instanceof DOMException && err.name === 'AbortError') return;
      setError(errorMessage(err, 'Unable to load users'));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  const openModal = () => {
    setForm(EMPTY_FORM);
    setErrors({});
    setSubmitError(null);
    setSaving(false);
    setModalOpen(true);
  };

  const validate = (state: CreateForm): Errors => {
    const next: Errors = {};
    if (!state.username.trim()) next.username = 'Username is required.';
    else if (!isValidUsername(state.username))
      next.username = '3–32 characters: letters, digits, dot, dash or underscore.';

    if (!state.email.trim()) next.email = 'Email is required.';
    else if (!isValidEmail(state.email)) next.email = 'Enter a valid email address.';

    if (!state.password) next.password = 'Password is required.';
    else if (state.password.length < 8) next.password = 'Use at least 8 characters.';

    return next;
  };

  const onSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (saving) return;

    const found = validate(form);
    setErrors(found);
    if (Object.keys(found).length > 0) return;

    const payload: CreateUserPayload = {
      username: form.username.trim(),
      email: form.email.trim(),
      password: form.password,
      role: form.role,
    };

    setSaving(true);
    setSubmitError(null);
    try {
      const res = await endpoints.createUser(payload);
      setUsers((prev) => [...prev, res.user]);
      setModalOpen(false);
      toast.success('User created', `${res.user.username} (${res.user.role})`);
    } catch (err) {
      setSubmitError(errorMessage(err, 'Could not create the user.'));
    } finally {
      setSaving(false);
    }
  };

  return (
    <>
      <div className="page-head">
        <div>
          <h1 className="page-head__title">{t('users.title')}</h1>
          <p className="page-head__desc">
            {users.length} panel account{users.length === 1 ? '' : 's'} with access to this node.
          </p>
        </div>
        <div className="page-head__actions">
          <Button icon={<Icon name="refresh" size={14} />} onClick={() => void load()} loading={loading}>
            Refresh
          </Button>
          <Button variant="primary" icon={<Icon name="plus" size={15} />} onClick={openModal}>
            Create user
          </Button>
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

      <section className="card">
        <div className="card__body card__body--flush">
          <Table caption="Panel users">
            <THead>
              <tr>
                <Th>{t('users.col.username')}</Th>
                <Th>{t('users.col.email')}</Th>
                <Th>{t('users.col.role')}</Th>
                <Th>{t('users.col.created')}</Th>
              </tr>
            </THead>
            <TBody>
              {users.length === 0 ? (
                <TableMessageRow colSpan={4}>
                  <EmptyState
                    icon="users"
                    title={loading ? 'Loading users…' : 'No users found'}
                    description="Create an account to give a teammate access to the panel."
                    action={
                      !loading ? (
                        <Button variant="primary" icon={<Icon name="plus" size={15} />} onClick={openModal}>
                          Create user
                        </Button>
                      ) : undefined
                    }
                  />
                </TableMessageRow>
              ) : (
                users.map((user) => (
                  <tr key={user.id}>
                    <Td>
                      <span className="table__name">{user.username}</span>
                    </Td>
                    <Td>
                      <span className="cell-mono">{user.email}</span>
                    </Td>
                    <Td>
                      <Badge tone={roleTone(user.role)}>{user.role}</Badge>
                    </Td>
                    <Td>
                      <span className="cell-muted">{user.created_at ? formatDate(user.created_at) : '—'}</span>
                    </Td>
                  </tr>
                ))
              )}
            </TBody>
          </Table>
        </div>
      </section>

      <Modal
        open={modalOpen}
        busy={saving}
        onClose={() => setModalOpen(false)}
        title="Create user"
        description="The new account can sign in immediately with the password you set."
        footer={
          <>
            <Button onClick={() => setModalOpen(false)} disabled={saving}>
              Cancel
            </Button>
            <Button variant="primary" type="submit" form="user-form" loading={saving}>
              Create user
            </Button>
          </>
        }
      >
        <form id="user-form" className="stack" onSubmit={onSubmit} noValidate>
          {submitError ? (
            <div className="alert" role="alert">
              <span>{submitError}</span>
            </div>
          ) : null}

          <Field label="Username" htmlFor="user-username" error={errors.username}>
            <TextInput
              id="user-username"
              name="username"
              value={form.username}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              placeholder="jdoe"
              disabled={saving}
              invalid={Boolean(errors.username)}
              onChange={(event) => setForm((prev) => ({ ...prev, username: event.target.value }))}
            />
          </Field>

          <Field label="Email" htmlFor="user-email" error={errors.email}>
            <TextInput
              id="user-email"
              name="email"
              type="email"
              value={form.email}
              autoComplete="off"
              spellCheck={false}
              placeholder="jdoe@example.com"
              disabled={saving}
              invalid={Boolean(errors.email)}
              onChange={(event) => setForm((prev) => ({ ...prev, email: event.target.value }))}
            />
          </Field>

          <Field label="Password" htmlFor="user-password" error={errors.password} hint="At least 8 characters.">
            <TextInput
              id="user-password"
              name="password"
              type="password"
              value={form.password}
              autoComplete="new-password"
              placeholder="••••••••"
              disabled={saving}
              invalid={Boolean(errors.password)}
              onChange={(event) => setForm((prev) => ({ ...prev, password: event.target.value }))}
            />
          </Field>

          <Field label="Role" htmlFor="user-role">
            <Select
              id="user-role"
              value={form.role}
              options={ROLE_OPTIONS}
              disabled={saving}
              onChange={(event) => setForm((prev) => ({ ...prev, role: event.target.value as Role }))}
            />
          </Field>
        </form>
      </Modal>
    </>
  );
}
