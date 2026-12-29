import { useState, type FormEvent } from 'react';
import { Navigate, useLocation } from 'react-router-dom';
import { errorMessage } from '../api/client';
import { Button } from '../components/Button';
import { Field, TextInput } from '../components/Field';
import { Icon } from '../components/Icon';
import { useAuth } from '../state/auth';

interface LocationState {
  from?: string;
}

export function LoginPage() {
  const { status, login } = useAuth();
  const location = useLocation();
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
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
      setError('Enter both a username and a password.');
      return;
    }

    setSubmitting(true);
    try {
      await login(username, password);
    } catch (err) {
      setError(errorMessage(err, 'Sign in failed. Check your credentials.'));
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
            <span className="login__title">OpsBay</span>
            <span className="login__subtitle">Server Control Panel</span>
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

          <Field label="Username" htmlFor="login-username">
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

          <Field label="Password" htmlFor="login-password">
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

          <Button type="submit" variant="primary" block loading={submitting}>
            {submitting ? 'Signing in…' : 'Sign in'}
          </Button>
        </form>

        <p className="login__hint">
          default: <code>admin</code> / <code>opsbay</code>
        </p>
      </div>
    </div>
  );
}
