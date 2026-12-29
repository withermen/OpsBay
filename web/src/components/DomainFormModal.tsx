import { useEffect, useMemo, useState, type FormEvent } from 'react';
import { endpoints, errorMessage } from '../api/client';
import type { Domain, DomainPatch, DomainPayload } from '../api/types';
import { isValidDocumentRoot, isValidHostname } from '../lib/format';
import { Button } from './Button';
import { Field, Select, Switch, TextInput } from './Field';
import { Modal } from './Modal';

const PHP_VERSIONS = ['7.4', '8.0', '8.1', '8.2', '8.3', '8.4'];

interface DomainFormModalProps {
  open: boolean;
  /** When provided the modal edits this domain, otherwise it creates one. */
  domain?: Domain | null;
  onClose: () => void;
  onSaved: (domain: Domain, mode: 'create' | 'edit') => void;
}

interface FormState {
  name: string;
  document_root: string;
  php_version: string;
  ssl_enabled: boolean;
}

type Errors = Partial<Record<keyof FormState, string>>;

const EMPTY: FormState = {
  name: '',
  document_root: '',
  php_version: '8.3',
  ssl_enabled: false,
};

export function DomainFormModal({ open, domain, onClose, onSaved }: DomainFormModalProps) {
  const isEdit = Boolean(domain);
  const [form, setForm] = useState<FormState>(EMPTY);
  const [errors, setErrors] = useState<Errors>({});
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  /* Reset the form whenever the modal opens. */
  useEffect(() => {
    if (!open) return;
    setForm(
      domain
        ? {
            name: domain.name,
            document_root: domain.document_root,
            php_version: domain.php_version,
            ssl_enabled: domain.ssl_enabled,
          }
        : EMPTY,
    );
    setErrors({});
    setSubmitError(null);
    setSaving(false);
  }, [open, domain]);

  const phpOptions = useMemo(() => {
    const all = new Set(PHP_VERSIONS);
    if (form.php_version) all.add(form.php_version);
    return Array.from(all)
      .sort((a, b) => a.localeCompare(b, undefined, { numeric: true }))
      .map((v) => ({ value: v, label: `PHP ${v}` }));
  }, [form.php_version]);

  const validate = (state: FormState): Errors => {
    const next: Errors = {};
    if (!state.name.trim()) next.name = 'Domain name is required.';
    else if (!isValidHostname(state.name)) next.name = 'Enter a valid hostname, e.g. example.com';

    if (!state.document_root.trim()) next.document_root = 'Document root is required.';
    else if (!isValidDocumentRoot(state.document_root))
      next.document_root = 'Must be an absolute path (e.g. /var/www/example.com) with no ".." segments.';

    if (!/^\d+\.\d+$/.test(state.php_version.trim())) next.php_version = 'Use a version like 8.3';

    return next;
  };

  const onSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (saving) return;

    const found = validate(form);
    setErrors(found);
    if (Object.keys(found).length > 0) return;

    const payload: DomainPayload = {
      name: form.name.trim().toLowerCase(),
      document_root: form.document_root.trim(),
      php_version: form.php_version.trim(),
      ssl_enabled: form.ssl_enabled,
    };

    setSaving(true);
    setSubmitError(null);
    try {
      if (domain) {
        const patch: DomainPatch = {};
        if (payload.name !== domain.name) patch.name = payload.name;
        if (payload.document_root !== domain.document_root) patch.document_root = payload.document_root;
        if (payload.php_version !== domain.php_version) patch.php_version = payload.php_version;
        if (payload.ssl_enabled !== domain.ssl_enabled) patch.ssl_enabled = payload.ssl_enabled;

        if (Object.keys(patch).length === 0) {
          onClose();
          return;
        }
        const res = await endpoints.patchDomain(domain.id, patch);
        onSaved(res.domain, 'edit');
      } else {
        const res = await endpoints.createDomain(payload);
        onSaved(res.domain, 'create');
      }
    } catch (err) {
      setSubmitError(errorMessage(err, 'Could not save the domain.'));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      busy={saving}
      title={isEdit ? `Edit ${domain?.name}` : 'Add domain'}
      description={
        isEdit
          ? 'Update the document root, PHP version or TLS setting for this virtual host.'
          : 'Register a new virtual host on this node.'
      }
      footer={
        <>
          <Button onClick={onClose} disabled={saving}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" form="domain-form" loading={saving}>
            {isEdit ? 'Save changes' : 'Create domain'}
          </Button>
        </>
      }
    >
      <form id="domain-form" className="stack" onSubmit={onSubmit} noValidate>
        {submitError ? (
          <div className="alert" role="alert">
            <span>{submitError}</span>
          </div>
        ) : null}

        <Field label="Domain name" htmlFor="domain-name" error={errors.name} hint="e.g. example.com">
          <TextInput
            id="domain-name"
            name="name"
            value={form.name}
            mono
            placeholder="example.com"
            autoCapitalize="none"
            spellCheck={false}
            disabled={saving}
            invalid={Boolean(errors.name)}
            onChange={(event) => setForm((prev) => ({ ...prev, name: event.target.value }))}
          />
        </Field>

        <Field
          label="Document root"
          htmlFor="domain-root"
          error={errors.document_root}
          hint="Absolute path, no “..” segments"
        >
          <TextInput
            id="domain-root"
            name="document_root"
            value={form.document_root}
            mono
            placeholder="/var/www/example.com"
            autoCapitalize="none"
            spellCheck={false}
            disabled={saving}
            invalid={Boolean(errors.document_root)}
            onChange={(event) => setForm((prev) => ({ ...prev, document_root: event.target.value }))}
          />
        </Field>

        <Field label="PHP version" htmlFor="domain-php" error={errors.php_version}>
          <Select
            id="domain-php"
            value={form.php_version}
            options={phpOptions}
            disabled={saving}
            onChange={(event) => setForm((prev) => ({ ...prev, php_version: event.target.value }))}
          />
        </Field>

        <div className="field">
          <Switch
            id="domain-ssl"
            checked={form.ssl_enabled}
            onChange={(checked) => setForm((prev) => ({ ...prev, ssl_enabled: checked }))}
            label="Enable SSL / TLS certificate"
          />
        </div>
      </form>
    </Modal>
  );
}
