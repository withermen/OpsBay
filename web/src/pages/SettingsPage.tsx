import { API_BASE, API_PREFIX } from '../api/client';
import { Badge } from '../components/Badge';
import { Button } from '../components/Button';
import { Switch } from '../components/Field';
import { Icon } from '../components/Icon';
import { useAuth } from '../state/auth';
import { useTheme } from '../state/theme';
import { initials } from '../lib/format';

export function SettingsPage() {
  const { user, logout, token } = useAuth();
  const { theme, setTheme } = useTheme();

  const apiBase = API_BASE || window.location.origin;
  const apiEndpoint = `${apiBase}${API_PREFIX}`;

  return (
    <>
      <div className="page-head">
        <div>
          <h1 className="page-head__title">Settings</h1>
          <p className="page-head__desc">Session details, API endpoint and appearance preferences.</p>
        </div>
      </div>

      <div className="grid grid--split">
        <div className="stack">
          <section className="card" aria-labelledby="account-title">
            <div className="card__head">
              <h2 className="card__title" id="account-title">
                Account
              </h2>
              <Badge tone={user?.role === 'admin' ? 'danger' : 'info'}>{user?.role ?? 'guest'}</Badge>
            </div>
            <div className="card__body">
              <div className="inline-actions" style={{ marginBottom: 16 }}>
                <span className="avatar" aria-hidden="true">
                  {initials(user?.username)}
                </span>
                <span>
                  <span className="table__name" style={{ display: 'block' }}>
                    {user?.username ?? 'unknown'}
                  </span>
                  <span className="cell-muted">{user?.email ?? '—'}</span>
                </span>
              </div>

              <div className="kv">
                <span className="kv__k">User ID</span>
                <span className="kv__v">{user?.id ?? '—'}</span>
                <span className="kv__k">Username</span>
                <span className="kv__v">{user?.username ?? '—'}</span>
                <span className="kv__k">Email</span>
                <span className="kv__v">{user?.email ?? '—'}</span>
                <span className="kv__k">Role</span>
                <span className="kv__v">{user?.role ?? '—'}</span>
                <span className="kv__k">Session</span>
                <span className="kv__v">{token ? 'Bearer token stored locally' : 'not signed in'}</span>
              </div>

              <div style={{ marginTop: 18 }}>
                <Button variant="danger" icon={<Icon name="logout" size={15} />} onClick={() => void logout()}>
                  Sign out
                </Button>
              </div>
            </div>
          </section>

          <section className="card" aria-labelledby="api-title">
            <div className="card__head">
              <h2 className="card__title" id="api-title">
                API
              </h2>
              <span className="card__hint">v1</span>
            </div>
            <div className="card__body">
              <div className="kv">
                <span className="kv__k">Base URL</span>
                <span className="kv__v">{apiBase}</span>
                <span className="kv__k">Prefix</span>
                <span className="kv__v">{API_PREFIX}</span>
                <span className="kv__k">Endpoint</span>
                <span className="kv__v">{apiEndpoint}</span>
                <span className="kv__k">Auth</span>
                <span className="kv__v">Authorization: Bearer &lt;token&gt;</span>
                <span className="kv__k">Token key</span>
                <span className="kv__v">localStorage[&quot;opsbay_token&quot;]</span>
              </div>
              <div className="alert alert--info" style={{ marginTop: 16 }}>
                <span className="alert__icon" aria-hidden="true">
                  <Icon name="info" size={15} />
                </span>
                <span>
                  In development, <code>/api</code> is proxied to <code>http://127.0.0.1:2082</code> by Vite.
                </span>
              </div>
            </div>
          </section>
        </div>

        <div className="stack">
          <section className="card" aria-labelledby="appearance-title">
            <div className="card__head">
              <h2 className="card__title" id="appearance-title">
                Appearance
              </h2>
              <span className="card__hint">saved locally</span>
            </div>
            <div className="card__body">
              <div className="field">
                <Switch
                  id="theme-switch"
                  checked={theme === 'light'}
                  onChange={(checked) => setTheme(checked ? 'light' : 'dark')}
                  label={theme === 'light' ? 'Light theme' : 'Dark theme'}
                />
                <span className="field__hint">
                  Persisted in <code>localStorage[&quot;opsbay_theme&quot;]</code>. Dark is the default.
                </span>
              </div>

              <div className="inline-actions" style={{ marginTop: 16 }}>
                <Button
                  size="sm"
                  icon={<Icon name="moon" size={14} />}
                  onClick={() => setTheme('dark')}
                  disabled={theme === 'dark'}
                >
                  Dark
                </Button>
                <Button
                  size="sm"
                  icon={<Icon name="sun" size={14} />}
                  onClick={() => setTheme('light')}
                  disabled={theme === 'light'}
                >
                  Light
                </Button>
              </div>
            </div>
          </section>

          <section className="card" aria-labelledby="about-title">
            <div className="card__head">
              <h2 className="card__title" id="about-title">
                About
              </h2>
            </div>
            <div className="card__body">
              <div className="kv">
                <span className="kv__k">Product</span>
                <span className="kv__v">OpsBay Control Panel</span>
                <span className="kv__k">Version</span>
                <span className="kv__v">0.1.0</span>
                <span className="kv__k">Stack</span>
                <span className="kv__v">React 18 · TypeScript · Vite</span>
                <span className="kv__k">API</span>
                <span className="kv__v">{API_PREFIX}</span>
              </div>
            </div>
          </section>
        </div>
      </div>
    </>
  );
}
