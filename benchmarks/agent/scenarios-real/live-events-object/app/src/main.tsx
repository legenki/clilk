import React from 'react';
import { createRoot } from 'react-dom/client';
import './styles.css';
import { LiveEventsTab } from './components/tabs/LiveEventsTab';
import project from './saved-project.json';

// The project as it came back from the generator and was saved.
createRoot(document.getElementById('root')!).render(<LiveEventsTab data={project.liveEvents as any} />);
