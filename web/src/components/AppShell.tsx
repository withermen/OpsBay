import { useEffect, useState, type ReactNode } from 'react';
import { NavLink, useLocation } from 'react-router-dom';
import { useAuth } from '../state/auth';
import { useTheme } from '../state/theme';
import { initials } from '../lib/format';
import { IconButton } from './Button';
import { Icon, type IconName } from './Icon';

interface NavEntry {
  to: string;
  label: string;
  icon: IconName;
  adminOnly?: boolean;
  end?: boolean;
}

const NAV: NavEntry[] = [
  { to: '/', label: 'Dashboard', icon: 'dashboard', end: true },
  { to: '/domains', label: 'Domains', icon: 'domains' },
  { to: '/processes', label: 'Processes', icon: 'processes' },
  { to: '/audit', label: 'Audit log', icon: 'audit' },
  { to: '/users', label: 'Users', icon: 'users', adminOnly: true },
  { to: '/settings', label: 'Settings', icon: 'settings' },
];

const TITLES: Record<string, { title: string; subtitle: string }> = {
  '/': { title: 'Dashboard', subtitle: 'Host health and live metrics' },
  '/domains': { title: 'Domains', subtitle: 'Virtual hosts, document roots and TLS' },
  '/processes': { title: 'Processes', subtitle: 'Live process explorer for this node' },
  '/audit': { title: 'Audit log', subtitle: 'Every mutating action on this node' },
  '/users': { title: 'Users', subtitle: 'Panel accounts and roles' },
  '/settings': { title: 'Settings', subtitle: 'Session, API and appearance' },
};

interface AppShellProps {
  children: ReactNode;
}

export function AppShell({ children }: AppShellProps) {
  const { user, isAdmin, logout } = useAuth();
  const { theme, toggleTheme } = useTheme();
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

  const meta = TITLES[location.pathname] ?? { title: 'OpsBay', subtitle: '' };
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
            <span className="brand__tag">Control Panel</span>
          </span>
        </NavLink>

        <nav className="nav" aria-label="Sections">
          <span className="nav__label">Manage</span>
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
              {entry.label}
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
            Sign out
          </button>
        </div>
      </aside>

      {navOpen ? <div className="nav-scrim" onClick={() => setNavOpen(false)} aria-hidden="true" /> : null}

      <div className="main">
        <header className="topbar">
          <IconButton label={navOpen ? 'Close navigation' : 'Open navigation'} className="topbar__menu" onClick={() => setNavOpen((v) => !v)}>
            <Icon name={navOpen ? 'close' : 'menu'} size={18} />
          </IconButton>
          <div>
            <p className="topbar__title">{meta.title}</p>
            {meta.subtitle ? <p className="topbar__subtitle">{meta.subtitle}</p> : null}
          </div>
          <div className="topbar__spacer" />
          <div className="topbar__actions">
            <IconButton
              label={theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'}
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
