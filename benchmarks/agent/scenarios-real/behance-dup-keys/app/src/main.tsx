import React from 'react';
import { createRoot } from 'react-dom/client';
import './styles.css';
import { BehanceTab } from './components/tabs/BehanceTab';
import project from './saved-project.json';

createRoot(document.getElementById('root')!).render(
  <BehanceTab data={project.behance} system={project.system} projectName={project.name} genre={project.genre} />
);
