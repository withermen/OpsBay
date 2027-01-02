import { useEffect, useState, type ReactNode } from 'react';
import { NavLink, useLocation } from 'react-router-dom';
import { useAuth } from '../state/auth';
import { useTheme } from '../state/theme';
import { LanguageSwitch, useI18n, type I18nKey } from '../lib/i18n';
import { initials } from '../lib/format';
import { IconButton } from './Button';
import { Icon, type IconName } from './Icon';

interface NavEntry {
  to: string;
  labelKey:
    | 'nav.dashboard'
    | 'nav.domains'
    | 'nav.files'
    | 'nav.certificates'
    | 'nav.cron'
    | 'nav.processes'
    | 'nav.audit'
    | 'nav.apiKeys'
    | 'nav.users'
    | 'nav.settings';
  icon: IconName;
  adminOnly?: boolean;
  end?: boolean;
}

const NAV: NavEntry[] = [
  { to: '/', labelKey: 'nav.dashboard', icon: 'dashboard', end: true },
  { to: '/domains', labelKey: 'nav.domains', icon: 'domains' },
  { to: '/files', labelKey: 'nav.files', icon: 'files' },
  { to: '/certificates', labelKey: 'nav.certificates', icon: 'lock' },
  { to: '/cron', labelKey: 'nav.cron', icon: 'processes' },
  { to: '/processes', labelKey: 'nav.processes', icon: 'processes' },
  { to: '/audit', labelKey: 'nav.audit', icon: 'audit' },
  { to: '/api-keys', labelKey: 'nav.apiKeys', icon: 'key' },
  { to: '/users', labelKey: 'nav.users', icon: 'users', adminOnly: true },
  { to: '/settings', labelKey: 'nav.settings', icon: 'settings' },
];

const TITLES: Record<string, { title: I18nKey; subtitle: I18nKey }> = {
  '/': { title: 'title.dashboard', subtitle: 'title.dashboard.sub' },
  '/domains': { title: 'title.domains', subtitle: 'title.domains.sub' },
  '/files': { title: 'title.files', subtitle: 'title.files.sub' },
  '/processes': { title: 'title.processes', subtitle: 'title.processes.sub' },
  '/audit': { title: 'title.audit', subtitle: 'title.audit.sub' },
  '/api-keys': { title: 'title.apiKeys', subtitle: 'title.apiKeys.sub' },
  '/users': { title: 'title.users', subtitle: 'title.users.sub' },
  '/settings': { title: 'title.settings', subtitle: 'title.settings.sub' },
};

interface AppShellProps {
  children: ReactNode;
}

export function AppShell({ children }: AppShellProps) {
  const { user, isAdmin, logout } = useAuth();
  const { theme, toggleTheme } = useTheme();
  const { t } = useI18n();
  const location = useLocation();
  const [navOpen, setNavOpen] = useState(false);

  /* Close the mobile drawer whenever the route changes. */
  useEffect(() => {
    setNavOpen(false);
  }, [location.pathname]);

  /* Escape closes the drawer. */
  useEffect(() => {
    if (!navOpen) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setNavOpen(false);
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [navOpen]);

  const meta = TITLES[location.pathname];
  const entries = NAV.filter((entry) => !entry.adminOnly || isAdmin);

  return (
    <div className={`app-shell${navOpen ? ' nav-open' : ''}`}>
      <aside className="sidebar" aria-label="Main navigation">
        <NavLink to="/" className="brand" aria-label="OpsBay dashboard">
          <span className="brand__mark" aria-hidden="true">
            OB
          </span>
          <span>
            <span className="brand__name">OpsBay</span>
            <span className="brand__tag">{t('nav.brandTag')}</span>
          </span>
        </NavLink>

        <nav className="nav" aria-label="Sections">
          <span className="nav__label">{t('nav.section.manage')}</span>
          {entries.map((entry) => (
            <NavLink
              key={entry.to}
              to={entry.to}
              end={entry.end}
              className={({ isActive }) => `nav__item${isActive ? ' is-active' : ''}`}
            >
              <span className="nav__icon" aria-hidden="true">
                <Icon name={entry.icon} size={16} />
              </span>
              {t(entry.labelKey)}
            </NavLink>
          ))}
        </nav>

        <div className="sidebar__footer">
          <div className="sidebar__user">
            <span className="avatar" aria-hidden="true">
              {initials(user?.username)}
            </span>
            <span className="sidebar__user-meta">
              <span className="sidebar__user-name">{user?.username ?? 'unknown'}</span>
              <span className="sidebar__user-role">{user?.role ?? 'guest'}</span>
            </span>
          </div>
          <button type="button" className="btn btn--ghost btn--block" onClick={() => void logout()}>
            <Icon name="logout" size={15} />
            {t('nav.signOut')}
          </button>
        </div>
      </aside>

      {navOpen ? <div className="nav-scrim" onClick={() => setNavOpen(false)} aria-hidden="true" /> : null}

      <div className="main">
        <header className="topbar">
          <IconButton
            label={navOpen ? t('nav.close') : t('nav.open')}
            className="topbar__menu"
            onClick={() => setNavOpen((v) => !v)}
          >
            <Icon name={navOpen ? 'close' : 'menu'} size={18} />
          </IconButton>
          <div className="topbar__titles">
            <p className="topbar__title">{meta ? t(meta.title) : 'OpsBay'}</p>
            {meta ? <p className="topbar__subtitle">{t(meta.subtitle)}</p> : null}
          </div>
          <div className="topbar__spacer" />
          <div className="topbar__actions">
            <LanguageSwitch />
            <IconButton
              label={theme === 'dark' ? t('theme.toLight') : t('theme.toDark')}
              onClick={toggleTheme}
            >
              <Icon name={theme === 'dark' ? 'sun' : 'moon'} size={17} />
            </IconButton>
          </div>
        </header>

        <main className="content">{children}</main>
      </div>
    </div>
  );
}
