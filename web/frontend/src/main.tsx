import { createRoot } from "react-dom/client";
import CssBaseline from "@mui/material/CssBaseline";
import "@fontsource/inter/latin-400.css";
import "@fontsource/inter/latin-500.css";
import "@fontsource/inter/latin-600.css";
import "@fontsource/inter/latin-700.css";
import AppTheme from "./theme/AppTheme";
import { DashboardLayout } from "./layouts/DashboardLayout";
import { PlatformOverview } from "./views/PlatformOverview";

const container = document.getElementById("root");
if (!container) {
  throw new Error("Missing frontend root");
}

createRoot(container).render(
  <AppTheme>
    <CssBaseline enableColorScheme />
    <DashboardLayout>
      <PlatformOverview />
    </DashboardLayout>
  </AppTheme>,
);
