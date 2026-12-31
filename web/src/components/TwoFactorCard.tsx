import { useCallback, useEffect, useState } from 'react';
import { endpoints, errorMessage } from '../api/client';
import { Badge } from './Badge';
import { Button } from './Button';
import { Field, TextInput } from './Field';
import { Icon } from './Icon';
import { useToast } from './Toast';
import { useI18n } from '../lib/i18n';

interface SetupState {
  secret: string;
  otpauthUrl: string;
}

/**
 * Two-factor authentication (TOTP) card rendered on the Settings page.
 * Handles the full enrolment flow: setup -> verify -> recovery codes -> disable.
 */
export function TwoFactorCard() {
  const { t } = useI18n();
  const toast = useToast();

  const [enabled, setEnabled] = useState(false);
  const [loading, setLoading] = useState(true);
  const [setup, setSetup] = useState<SetupState | null>(null);
  const [code, setCode] = useState('');
  const [recoveryCodes, setRecoveryCodes] = useState<string[]>([]);
  const [disabling, setDisabling] = useState(false);
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await endpoints.totpStatus();
      setEnabled(res.enabled);
      if (!res.pending) setSetup(null);
      setError(null);
    } catch (err) {
      setError(errorMessage(err, t('settings.twofa.failed')));
    } finally {
      setLoading(false);
    }
  }, [t]);

  useEffect(() => {
    void load();
  }, [load]);

  const startSetup = async () => {
    setBusy(true);
    setError(null);
    setRecoveryCodes([]);
    try {
      const res = await endpoints.totpSetup();
      setSetup({ secret: res.secret, otpauthUrl: res.otpauth_url });
      setCode('');
    } catch (err) {
      setError(errorMessage(err, t('settings.twofa.failed')));
    } finally {
      setBusy(false);
    }
  };

  const verify = async () => {
    if (busy) return;
    if (!code.trim()) {
      setError(t('settings.twofa.code'));
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const res = await endpoints.totpEnable(code.trim());
      setRecoveryCodes(res.recovery_codes ?? []);
      setSetup(null);
      setCode('');
      setEnabled(true);
      toast.success(t('settings.twofa.enabledToast'));
    } catch (err) {
      setError(errorMessage(err, t('settings.twofa.failed')));
    } finally {
      setBusy(false);
    }
  };

  const disable = async () => {
    if (busy) return;
    if (!password) {
      setError(t('settings.twofa.password'));
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await endpoints.totpDisable(password);
      setPassword('');
      setDisabling(false);
      setRecoveryCodes([]);
      setEnabled(false);
      toast.success(t('settings.twofa.disabledToast'));
    } catch (err) {
      setError(errorMessage(err, t('settings.twofa.failed')));
    } finally {
      setBusy(false);
    }
  };

  const copy = async (value: string) => {
    try {
      await navigator.clipboard.writeText(value);
      toast.info(t('apikeys.copied'));
    } catch {
      toast.error(t('apikeys.copied'));
    }
  };

  return (
    <section className="card" aria-labelledby="twofa-title">
      <div className="card__head">
        <h2 className="card__title" id="twofa-title">
          {t('settings.twofa.title')}
        </h2>
        {loading ? (
          <span className="spinner" aria-hidden="true" />
        ) : (
          <Badge tone={enabled ? 'success' : 'neutral'}>
            {enabled ? t('settings.twofa.enabled') : t('settings.twofa.disabled')}
          </Badge>
        )}
      </div>
      <div className="card__body">
        <p className="cell-muted" style={{ marginTop: 0 }}>
          {t('settings.twofa.desc')}
        </p>

        {error ? (
          <div className="alert" role="alert" style={{ marginBottom: 12 }}>
            <span className="alert__icon" aria-hidden="true">
              <Icon name="alert" size={15} />
            </span>
            <span>{error}</span>
          </div>
        ) : null}

        {recoveryCodes.length > 0 ? (
          <div className="twofa-recovery">
            <div className="twofa-recovery__head">
              <strong>{t('settings.twofa.recoveryCodes')}</strong>
              <Button size="sm" icon={<Icon name="copy" size={13} />} onClick={() => void copy(recoveryCodes.join('\n'))}>
                {t('apikeys.copy')}
              </Button>
            </div>
            <ul className="twofa-recovery__list">
              {recoveryCodes.map((value) => (
                <li key={value}>
                  <code>{value}</code>
                </li>
              ))}
            </ul>
            <p className="field__hint">{t('settings.twofa.recoveryWarning')}</p>
          </div>
        ) : null}

        {!enabled && !setup ? (
          <div style={{ marginTop: 14 }}>
            <Button variant="primary" icon={<Icon name="shield" size={14} />} onClick={() => void startSetup()} loading={busy}>
              {t('settings.twofa.setup')}
            </Button>
          </div>
        ) : null}

        {!enabled && setup ? (
          <div className="stack" style={{ marginTop: 14 }}>
            <p className="field__hint">{t('settings.twofa.setupDesc')}</p>
            <div className="secret-box">
              <code className="secret-box__value">{setup.secret}</code>
              <Button size="sm" icon={<Icon name="copy" size={13} />} onClick={() => void copy(setup.secret)}>
                {t('apikeys.copy')}
              </Button>
            </div>
            <div className="secret-box">
              <code className="secret-box__value secret-box__value--url">{setup.otpauthUrl}</code>
              <Button size="sm" icon={<Icon name="copy" size={13} />} onClick={() => void copy(setup.otpauthUrl)}>
                {t('apikeys.copy')}
              </Button>
            </div>
            <Field label={t('settings.twofa.code')} htmlFor="twofa-code" hint={t('login.totpHint')}>
              <TextInput
                id="twofa-code"
                value={code}
                onChange={(event) => setCode(event.target.value)}
                placeholder={t('settings.twofa.codePlaceholder')}
                inputMode="numeric"
                autoComplete="one-time-code"
                maxLength={11}
                mono
                disabled={busy}
              />
            </Field>
            <div className="inline-actions">
              <Button variant="primary" onClick={() => void verify()} loading={busy}>
                {t('settings.twofa.verify')}
              </Button>
              <Button onClick={() => setSetup(null)} disabled={busy}>
                {t('settings.twofa.cancel')}
              </Button>
            </div>
          </div>
        ) : null}

        {enabled ? (
          <div style={{ marginTop: 14 }}>
            {!disabling ? (
              <Button variant="danger" icon={<Icon name="unlock" size={14} />} onClick={() => setDisabling(true)}>
                {t('settings.twofa.disable')}
              </Button>
            ) : (
              <div className="stack">
                <p className="field__hint">{t('settings.twofa.disableDesc')}</p>
                <Field label={t('settings.twofa.password')} htmlFor="twofa-password">
                  <TextInput
                    id="twofa-password"
                    type="password"
                    value={password}
                    onChange={(event) => setPassword(event.target.value)}
                    autoComplete="current-password"
                    disabled={busy}
                  />
                </Field>
                <div className="inline-actions">
                  <Button variant="danger" onClick={() => void disable()} loading={busy}>
                    {t('settings.twofa.disable')}
                  </Button>
                  <Button
                    onClick={() => {
                      setDisabling(false);
                      setPassword('');
                    }}
                    disabled={busy}
                  >
                    {t('settings.twofa.cancel')}
                  </Button>
                </div>
              </div>
            )}
          </div>
        ) : null}
      </div>
    </section>
  );
}
