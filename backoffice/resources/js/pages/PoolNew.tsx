import { Link } from '@inertiajs/react';
import Layout from '../Layout';
import ProviderEditor, { type ProviderType } from '../ProviderEditor';

export default function PoolNew(props: { driver: ProviderType; options: string[]; version: string; list: string }) {
    return <Layout title="Add pool" action={<Link href={props.list} className="btn btn-outline-secondary">All pools</Link>}>
        <section className="card form-card">
            <ProviderEditor {...props} title="Pool settings" />
        </section>
    </Layout>;
}
