import { useState } from "react";
import { Link, Navigate, Route, Routes, useLocation } from "react-router-dom";
import { Input, Layout, Menu, Space } from "antd";
import EnvList from "./pages/EnvList";
import EnvDetail from "./pages/EnvDetail";
import WorkflowList from "./pages/WorkflowList";
import WorkflowTasks from "./pages/WorkflowTasks";

const read = () => { try { return localStorage.getItem("projectKey") ?? "demo"; } catch { return "demo"; } };

export default function App() {
  const [project, setProject] = useState(read);
  const { pathname } = useLocation();
  const sel = pathname.startsWith("/workflows") ? "workflows" : "envs";
  const onProject = (v: string) => { setProject(v); try { localStorage.setItem("projectKey", v); } catch { /* ignore */ } };

  return (
    <Layout style={{ minHeight: "100vh" }}>
      <Layout.Header style={{ display: "flex", alignItems: "center", gap: 24 }}>
        <span style={{ color: "#fff", fontWeight: 600 }}>Zadig Console</span>
        <Menu theme="dark" mode="horizontal" selectedKeys={[sel]} style={{ flex: 1 }}
          items={[
            { key: "envs", label: <Link to="/envs">环境</Link> },
            { key: "workflows", label: <Link to="/workflows">流水线</Link> },
          ]} />
        <Space><span style={{ color: "#fff" }}>项目</span>
          <Input value={project} onChange={(e) => onProject(e.target.value)} style={{ width: 160 }} /></Space>
      </Layout.Header>
      <Layout.Content style={{ padding: 24 }}>
        <Routes>
          <Route path="/" element={<Navigate to="/envs" replace />} />
          <Route path="/envs" element={<EnvList project={project} />} />
          <Route path="/envs/:name" element={<EnvDetail project={project} />} />
          <Route path="/workflows" element={<WorkflowList project={project} />} />
          <Route path="/workflows/:name" element={<WorkflowTasks project={project} />} />
        </Routes>
      </Layout.Content>
    </Layout>
  );
}
