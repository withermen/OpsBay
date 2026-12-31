import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { clearToken, endpoints, errorMessage, getToken, onUnauthorized, setToken } from '../api/client';
import type { User } from '../api/types';

export type AuthStatus = 'loading' | 'authenticated' | 'anonymous';

interface AuthContextValue {
  status: AuthStatus;
  token: string | null;
  user: User | null;
  isAdmin: boolean;
  login: (username: string, password: string, totp?: string) => Promise<void>;
  logout: () => Promise<void>;
}

const AuthContext = createContext<AuthContextValue | null>(null);

export function AuthProvider({ children }: { children: ReactNode }) {
  const [status, setStatus] = useState<AuthStatus>(() => (getToken() ? 'loading' : 'anonymous'));
  const [token, setTokenState] = useState<string | null>(() => getToken());
  const [user, setUser] = useState<User | null>(null);
  const bootstrapped = useRef(false);

  const dropSession = useCallback(() => {
    clearToken();
    setTokenState(null);
    setUser(null);
    setStatus('anonymous');
  }, []);

  /* 401 anywhere in the app -> drop the session (router redirects to /login). */
  useEffect(() => {
    onUnauthorized(() => dropSession());
    return () => onUnauthorized(null);
  }, [dropSession]);

  /* Bootstrap: validate the stored token with GET /api/v1/auth/me. */
  useEffect(() => {
    if (bootstrapped.current) return;
    bootstrapped.current = true;

    const existing = getToken();
    if (!existing) {
      setStatus('anonymous');
      return;
    }

    let cancelled = false;
    (async () => {
      try {
        const res = await endpoints.me();
        if (cancelled) return;
        setUser(res.user);
        setTokenState(existing);
        setStatus('authenticated');
      } catch {
        if (cancelled) return;
        dropSession();
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [dropSession]);

  const login = useCallback(async (username: string, password: string, totp?: string) => {
    const res = await endpoints.login(username.trim(), password, totp);
    setToken(res.token);
    setTokenState(res.token);
    setUser(res.user);
    setStatus('authenticated');
  }, []);

  const logout = useCallback(async () => {
    try {
      if (getToken()) await endpoints.logout();
    } catch (err) {
      // Even if the server call fails, the local session must be dropped.
      console.warn('logout failed:', errorMessage(err));
    } finally {
      dropSession();
    }
  }, [dropSession]);

  const value = useMemo<AuthContextValue>(
    () => ({
      status,
      token,
      user,
      isAdmin: user?.role === 'admin',
      login,
      logout,
    }),
    [status, token, user, login, logout],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error('useAuth must be used inside <AuthProvider>');
  return ctx;
}
