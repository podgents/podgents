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

import { App } from "./App";

const container = document.getElementById("root");
if (!container) throw new Error("#root is missing");

createRoot(container).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
