import AccessEditor from '../AccessEditor';
import Layout from '../Layout';

export default function AccessNew() {
    return (
        <Layout title="Add user" description="Create a browser account with a temporary password.">
            <section className="card form-card"><AccessEditor /></section>
        </Layout>
    );
}
