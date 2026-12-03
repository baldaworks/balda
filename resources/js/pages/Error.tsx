import Layout from '../Layout';
export default function Error({ error }: { error: { status: number; message: string } }) {
    return (
        <Layout title={'Error ' + error.status}>
            <div className="alert alert-danger" role="alert">
                {error.message}
            </div>
        </Layout>
    );
}
