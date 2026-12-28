import { Link } from '@inertiajs/react';
import Layout from '../Layout';

export default function MCPRecovery({ savedPath, list }: { savedPath: string; list: string }) {
    return (
        <Layout title="Connection change saved">
            <p role="status" className="alert alert-info">The change was saved. Its current state is temporarily unavailable.</p>
            <div className="action-row">
                <a className="btn btn-primary" href={savedPath}>Open saved connection</a>
                <Link className="btn btn-outline-secondary" href={list}>All MCP servers</Link>
            </div>
        </Layout>
    );
}
