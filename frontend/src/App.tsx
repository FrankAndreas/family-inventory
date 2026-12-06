import type { ReactElement } from 'react';
import { useTranslation } from 'react-i18next';
import { BrowserRouter, Navigate, Route, Routes, useSearchParams } from 'react-router-dom';
import { AuthProvider, useAuth } from './AuthContext';
import Layout from './components/Layout';
import Bin from './pages/Bin';
import Home from './pages/Home';
import NewFromBudget from './pages/NewFromBudget';
import NoAccess from './pages/NoAccess';
import ThingEdit from './pages/ThingEdit';
import ThingView from './pages/ThingView';
import Things from './pages/Things';

// Not logged in: the API's 401 has already sent the browser to the family hub's login
function RequireAuth({ children }: { children: ReactElement }) {
    const { t } = useTranslation();
    const { state } = useAuth();
    if (state === 'no_access') return <NoAccess />;
    if (state === 'hub_unavailable') return <NoAccess hubDown />;
    if (state !== 'in') return <p className="p-6 text-muted">{t('common.loading')}</p>;
    return children;
}

// /neu from a booking or investment of the budget (the budget's button) or a blank form
function New() {
    const [params] = useSearchParams();
    return params.has('budget_transaction') || params.has('budget_asset') ? <NewFromBudget /> : <ThingEdit />;
}

export default function App() {
    return (
        <AuthProvider>
            <BrowserRouter>
                <Routes>
                    <Route
                        element={
                            <RequireAuth>
                                <Layout />
                            </RequireAuth>
                        }
                    >
                        <Route index element={<Home />} />
                        <Route path="sachen" element={<Things />} />
                        <Route path="sachen/:id" element={<ThingView />} />
                        <Route path="sachen/:id/bearbeiten" element={<ThingEdit />} />
                        <Route path="neu" element={<New />} />
                        <Route path="papierkorb" element={<Bin />} />
                    </Route>
                    <Route path="*" element={<Navigate to="/" replace />} />
                </Routes>
            </BrowserRouter>
        </AuthProvider>
    );
}
