import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

// Order matters: tokens before the Tailwind base layer, and Gent styles after product components.
import "./styles/tokens.css";
import "./styles/gent.css";
import "./styles/presence.css";
import "./styles/base.css";
import "./styles/catalog.css";
import "./styles/conversation.css";
import "./styles/plaza.css";
import "./styles/topicCards.css";
import "./styles/infra.css";
import "./styles/console.css";
import "./styles/automationFlow.css";
import "./styles/ops.css";
import "./styles/projects.css";

import { App } from "./App";
import { resolveInitialLocale } from "./lib/i18n";
import { loadLocaleMessages } from "./lib/messages";

const container = document.getElementById("root");
if (!container) throw new Error("#root is missing");

// Preload only the active locale chunk before mounting so `t()` stays synchronous with zero flash.
const initialLocale = resolveInitialLocale();
void loadLocaleMessages(initialLocale)
  .catch(() => undefined)
  .finally(() => {
    createRoot(container).render(
      <StrictMode>
        <App />
      </StrictMode>,
    );
  });
