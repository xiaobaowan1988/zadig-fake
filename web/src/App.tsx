import { useState } from "react";
import { Link, Navigate, Route, Routes, useLocation } from "react-router-dom";
import { Button, Input } from "antd";
import type { AuthUser } from "./AuthGate";
import { CloseOutlined, AppstoreOutlined, ApartmentOutlined, CodeOutlined, ExperimentOutlined, ScanOutlined, SettingOutlined, TagsOutlined, BuildOutlined } from "@ant-design/icons";
import EnvPage from "./pages/EnvPage";
import ServiceDetail from "./pages/ServiceDetail";
import WorkflowList from "./pages/WorkflowList";
import WorkflowTasks from "./pages/WorkflowTasks";
import TaskDetail from "./pages/TaskDetail";
import { BuildsPage, ServicesPage, VersionsPage } from "./pages/ListPages";
import { CodeScanPage, TestingPage } from "./pages/QualityPages";
import WorkflowEditor from "./pages/WorkflowEditor";

const read = () => { try { return localStorage.getItem("projectKey") ?? "demo"; } catch { return "demo"; } };

export default function App({ user, onLogout }: { user: AuthUser; onLogout: () => void }) {
  const [project, setProject] = useState(read);
  const { pathname } = useLocation();
  const tab = ["workflows", "services", "builds", "testing", "codescan", "versions"].find((t) => pathname.startsWith(`/${t}`)) ?? "envs";
  const inWorkflow = tab === "workflows";
  const TAB_LABEL: Record<string, string> = { envs: "环境", workflows: "工作流", services: "服务", builds: "构建", testing: "测试", codescan: "代码扫描", versions: "版本管理" };
  const onProject = (v: string) => { setProject(v); try { localStorage.setItem("projectKey", v); } catch { /* ignore */ } };
  const crumbs = pathname.startsWith("/envs") ? pathname.split("/").filter(Boolean).slice(1).filter((x) => x !== "services") : pathname.split("/").filter(Boolean).slice(1);

  return (
    <div className="zd-shell">
      <aside className="zd-side">
        <CloseOutlined className="zd-logo" />
        <ApartmentOutlined /><AppstoreOutlined /><BuildOutlined /><ExperimentOutlined />
        <span style={{ flex: 1 }} /><SettingOutlined style={{ marginBottom: 16 }} />
      </aside>
      <div className="zd-main">
        <div className="zd-top">
          <span>项目</span><span className="sep">&gt;</span>
          <Input size="small" value={project} onChange={(e) => onProject(e.target.value)} style={{ width: 160 }} />
          <span className="sep">&gt;</span><span className={crumbs.length ? "" : "cur"}>{TAB_LABEL[tab]}</span>
          {crumbs.map((c, i) => (<span key={c} style={{ display: "contents" }}><span className="sep">&gt;</span><span className={i === crumbs.length - 1 ? "cur" : ""}>{c}</span></span>))}
          <span style={{ flex: 1 }} /><span>{user.name || user.account}</span><Button size="small" type="link" onClick={onLogout}>退出登录</Button>
        </div>
        <nav className="zd-nav">
          {([["workflows", "工作流", <ApartmentOutlined />], ["envs", "环境", <CodeOutlined />], ["services", "服务", <AppstoreOutlined />], ["builds", "构建", <BuildOutlined />],
            ["testing", "测试", <ExperimentOutlined />], ["codescan", "代码扫描", <ScanOutlined />], ["versions", "版本管理", <TagsOutlined />]] as [string, string, React.ReactNode][]).map(([k, label, icon]) => (
            <Link key={k} to={`/${k}`} className={tab === k ? "active" : ""}>{icon}{label}</Link>))}
          <span className="spacer" id="zd-nav-extra" />
        </nav>
        <main className="zd-content">
          <Routes>
            <Route path="/" element={<Navigate to="/envs" replace />} />
            <Route path="/envs" element={<EnvPage project={project} />} />
            <Route path="/envs/:name" element={<EnvPage project={project} />} />
            <Route path="/envs/:name/services/:service" element={<ServiceDetail project={project} />} />
            <Route path="/workflows" element={<WorkflowList project={project} />} />
            <Route path="/workflows/new" element={<WorkflowEditor project={project} />} />
            <Route path="/workflows/:name/edit" element={<WorkflowEditor project={project} />} />
            <Route path="/workflows/:name/tasks/:id" element={<TaskDetail project={project} />} />
            <Route path="/workflows/:name" element={<WorkflowTasks project={project} />} />
            <Route path="/services" element={<ServicesPage project={project} />} />
            <Route path="/builds" element={<BuildsPage project={project} />} />
            <Route path="/testing" element={<TestingPage project={project} />} />
            <Route path="/codescan" element={<CodeScanPage project={project} />} />
            <Route path="/versions" element={<VersionsPage project={project} />} />
          </Routes>
        </main>
      </div>
    </div>
  );
}
