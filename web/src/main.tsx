import './theme/appearanceBootstrap';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import './styles/skin.css';
import './styles/base.css';
import { App } from './app';

async function bootstrap(): Promise<void> {
  if (import.meta.env.DEV && import.meta.env.VITE_API_MODE !== 'proxy') {
    const { startBrowserMock } = await import('./mock/browser');
    await startBrowserMock();
  }

  document.getElementById('unsupported-browser')?.remove();

  const rootElement = document.getElementById('root');
  if (rootElement) {
    createRoot(rootElement).render(
      <StrictMode>
        <App />
      </StrictMode>,
    );
  }
}

if (document.documentElement.classList.contains('motif-supported')) {
  void bootstrap();
}
