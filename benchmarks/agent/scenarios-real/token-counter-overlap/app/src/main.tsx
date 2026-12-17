import React, { useState } from 'react';
import { createRoot } from 'react-dom/client';
import './styles.css';

// Project view markup as rendered by ProjectView.tsx and App.tsx at this commit.
const TABS = [
  { id: 0, num: '01', label: 'Погружение' },
  { id: 1, num: '02', label: 'Стратегия' },
  { id: 2, num: '03', label: 'Дизайн' },
  { id: 3, num: '04', label: 'Система' },
  { id: 4, num: '05', label: 'Запуск' },
  { id: 5, num: '06', label: 'Behance' },
  { id: 6, num: '07', label: 'Press Kit' },
  { id: 7, num: '08', label: 'Декларации' },
];
const tokenUsage = { inputTokens: 48210, outputTokens: 19387, totalTokens: 67597, requests: 9 };

function App() {
  const [currentTab, setCurrentTab] = useState(0);
  return (
    <div className="app">
      <div className="project-main">
        <div className="floating-bottom-nav">
          {TABS.map(tab => (
            <button key={tab.id} className={`floating-nav-tab${currentTab === tab.id ? ' active' : ''}`} onClick={() => setCurrentTab(tab.id)}>
              <span className="floating-nav-num">{tab.num}</span>
              <span>{tab.label}</span>
            </button>
          ))}
        </div>
        <div className="tab-content-wrapper">
          <h2>{TABS[currentTab].num} {TABS[currentTab].label}</h2>
          <p>Night Bus · synthwave · EP</p>
        </div>
      </div>
      {tokenUsage.requests > 0 && (
        <div className="token-counter" title={`Вход: ${tokenUsage.inputTokens.toLocaleString('ru-RU')} · Выход: ${tokenUsage.outputTokens.toLocaleString('ru-RU')}`}>
          <span className="token-counter-value">{tokenUsage.totalTokens.toLocaleString('ru-RU')} токенов</span>
          <span className="token-counter-meta">↑{tokenUsage.inputTokens.toLocaleString('ru-RU')} ↓{tokenUsage.outputTokens.toLocaleString('ru-RU')} · {tokenUsage.requests} запр.</span>
        </div>
      )}
    </div>
  );
}

createRoot(document.getElementById('root')!).render(<App />);
