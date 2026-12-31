import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "./tokens.css";
import "./styles.css";
import "./connectors.css";
import "./bot-portal.css";
import "./bot-memory.css";
import "./user-memory.css";
import "./desktop-settings.css";
import "./desktop-releases.css";
import "./floating-question-popover.css";
import "./enterprise-roles.css";
import "./quota-audit.css";
import "./sidebar-apps.css";
import "./bot-avatar.css";
import "./bot-side-cards.css";
import "./templates-kb.css";
import App from "./App";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
