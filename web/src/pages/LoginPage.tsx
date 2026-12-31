import { useState, type FormEvent } from 'react';
import { Navigate, useLocation } from 'react-router-dom';
import { ApiError, errorMessage } from '../api/client';
import { Button } from '../components/Button';
import { Field, TextInput } from '../components/Field';
import { Icon } from '../components/Icon';
import { LanguageSwitch, useI18n } from '../lib/i18n';
import { useAuth } from '../state/auth';

interface LocationState {
  from?: string;
}

export function LoginPage() {
  const { status, login } = useAuth();
  const { t } = useI18n();
  const location = useLocation();
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [totp, setTotp] = useState('');
  const [needsTotp, setNeedsTotp] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  const state = location.state as LocationState | null;
  const redirectTo = state?.from && state.from !== '/login' ? state.from : '/';

  if (status === 'authenticated') return <Navigate to={redirectTo} replace />;

  const onSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (submitting) return;
    setError(null);

    if (!username.trim() || !password) {
      setError(t('login.missing'));
      return;
    }
    if (needsTotp && !totp.trim()) {
      setError(t('login.totpRequired'));
      return;
    }

    setSubmitting(true);
    try {
      await login(username, password, needsTotp ? totp.trim() : undefined);
    } catch (err) {
      // The server asks for a second factor when 2FA is enabled on the account.
      if (err instanceof ApiError && err.code === 'totp_required') {
        setNeedsTotp(true);
        setError(t('login.totpRequired'));
      } else if (err instanceof ApiError && err.code === 'invalid_totp') {
        setNeedsTotp(true);
        setError(errorMessage(err, t('login.failed')));
      } else {
        setError(errorMessage(err, t('login.failed')));
      }
      setSubmitting(false);
    }
  };

  return (
    <div className="login">
      <div className="login__card">
        <div className="login__brand">
          <span className="brand__mark" aria-hidden="true">
            OB
          </span>
          <span>
            <span className="login__title">{t('login.title')}</span>
            <span className="login__subtitle">{t('login.subtitle')}</span>
          </span>
          <span className="login__lang">
            <LanguageSwitch />
          </span>
        </div>

        <form className="login__form" onSubmit={onSubmit} noValidate>
          {error ? (
            <div className="alert" role="alert">
              <span className="alert__icon" aria-hidden="true">
                <Icon name="alert" size={15} />
              </span>
              <span>{error}</span>
            </div>
          ) : null}

          <Field label={t('login.username')} htmlFor="login-username">
            <TextInput
              id="login-username"
              name="username"
              value={username}
              onChange={(event) => setUsername(event.target.value)}
              autoComplete="username"
              autoCapitalize="none"
              spellCheck={false}
              placeholder="admin"
              disabled={submitting}
              invalid={Boolean(error)}
              autoFocus
            />
          </Field>

          <Field label={t('login.password')} htmlFor="login-password">
            <TextInput
              id="login-password"
              name="password"
              type="password"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              autoComplete="current-password"
              placeholder="••••••••"
              disabled={submitting}
              invalid={Boolean(error)}
            />
          </Field>

          {needsTotp ? (
            <Field label={t('login.totp')} htmlFor="login-totp" hint={t('login.totpHint')}>
              <TextInput
                id="login-totp"
                name="totp"
                value={totp}
                onChange={(event) => setTotp(event.target.value)}
                inputMode="numeric"
                autoComplete="one-time-code"
                placeholder="123456"
                maxLength={11}
                mono
                disabled={submitting}
                invalid={Boolean(error)}
                autoFocus
              />
            </Field>
          ) : null}

          <Button type="submit" variant="primary" block loading={submitting}>
            {submitting ? t('login.signingIn') : t('login.signIn')}
          </Button>
        </form>

        <p className="login__hint">
          {t('login.hint')} <code>admin</code> / <code>opsbay</code>
        </p>
      </div>
    </div>
  );
}
