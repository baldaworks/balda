import AccessEditor from '../AccessEditor';
import Layout from '../Layout';

export default function AccessNew() {
    return (
        <Layout title="Add user">
            <section className="card"><AccessEditor /></section>
        </Layout>
    );
}
