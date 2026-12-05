import DefaultTheme from "vitepress/theme";
import { createMermaidRenderer } from "vitepress-mermaid-renderer";
import "./custom.css";

export default {
  extends: DefaultTheme,
  enhanceApp() {
    if (!import.meta.env.SSR) {
      createMermaidRenderer({
        static: true,
        theme: "dark",
        themeVariables: {
          primaryColor: "#132a2a",
          primaryTextColor: "#f0f7f5",
          primaryBorderColor: "#7df9d2",
          lineColor: "#7df9d2",
          secondaryColor: "#10161d",
          tertiaryColor: "#0d1218",
        },
      });
    }
  },
};
