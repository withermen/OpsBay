import { Navigate, Route, Routes, useLocation } from 'react-router-dom';
import { AppShell } from './components/AppShell';
import { EmptyState } from './components/EmptyState';
import { ApiKeysPage } from './pages/ApiKeysPage';
import { AuditPage } from './pages/AuditPage';
import { CertificatesPage } from './pages/CertificatesPage';
import { CronPage } from './pages/CronPage';
import { DashboardPage } from './pages/DashboardPage';
import { DomainsPage } from './pages/DomainsPage';
import { FilesPage } from './pages/FilesPage';
import { LoginPage } from './pages/LoginPage';
import { ProcessesPage } from './pages/ProcessesPage';
import { SettingsPage } from './pages/SettingsPage';
import { UsersPage } from './pages/UsersPage';
import { useAuth } from './state/auth';

function BootScreen() {
  return (
    <div className="boot">
      <div className="boot__inner">
        <span className="brand__mark" aria-hidden="true">
          OB
        </span>
        <span className="spinner" aria-hidden="true" />
        <p>Restoring session…</p>
      </div>
    </div>
  );
}

function RequireAuth({ children }: { children: React.ReactNode }) {
  const { status } = useAuth();
  const location = useLocation();

  if (status === 'loading') return <BootScreen />;
  if (status !== 'authenticated') {
    return <Navigate to="/login" replace state={{ from: location.pathname }} />;
  }
  return <>{children}</>;
}

function RequireAdmin({ children }: { children: React.ReactNode }) {
  const { isAdmin } = useAuth();
  if (!isAdmin) {
    return (
      <div className="card">
        <EmptyState
          icon="shield"
          title="Administrator access required"
          description="Your account does not have permission to view this page."
        />
      </div>
    );
  }
  return <>{children}</>;
}

function NotFound() {
  return (
    <div className="card">
      <EmptyState
        icon="alert"
        title="Page not found"
        description="The page you were looking for does not exist in this control panel."
      />
    </div>
  );
}

export default function App() {
  const { status } = useAuth();

  return (
    <Routes>
      <Route
        path="/login"
        element={status === 'loading' ? <BootScreen /> : <LoginPage />}
      />
      <Route
        path="/*"
        element={
          <RequireAuth>
            <AppShell>
              <Routes>
                <Route path="/" element={<DashboardPage />} />
                <Route path="/domains" element={<DomainsPage />} />
                <Route path="/files" element={<FilesPage />} />
                <Route path="/certificates" element={<CertificatesPage />} />
                <Route path="/cron" element={<CronPage />} />
                <Route path="/processes" element={<ProcessesPage />} />
                <Route path="/audit" element={<AuditPage />} />
                <Route path="/api-keys" element={<ApiKeysPage />} />
                <Route
                  path="/users"
                  element={
                    <RequireAdmin>
                      <UsersPage />
                    </RequireAdmin>
                  }
                />
                <Route path="/settings" element={<SettingsPage />} />
                <Route path="*" element={<NotFound />} />
              </Routes>
            </AppShell>
          </RequireAuth>
        }
      />
    </Routes>
  );
}
