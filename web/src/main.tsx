import React from "react";
import ReactDOM from "react-dom/client";
import { BrowserRouter } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ConfigProvider } from "antd";
import zhCN from "antd/locale/zh_CN";
import "antd/dist/reset.css";
import "./styles.css";
import App from "./App";
import AuthGate from "./AuthGate";

ReactDOM.createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: 1 } } })}>
      <ConfigProvider locale={zhCN} theme={{ token: { colorPrimary: "#0066ff", borderRadius: 3, fontSize: 14 } }}>
        <AuthGate>{(user, logout) => <BrowserRouter><App user={user} onLogout={logout} /></BrowserRouter>}</AuthGate>
      </ConfigProvider>
    </QueryClientProvider>
  </React.StrictMode>,
);
