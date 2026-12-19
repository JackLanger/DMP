import {useEffect, useState} from 'react'

type View = { version: number; kind: string; url: string }
type Capability = { name: string; view: View }
type Service = { serviceId: string; capabilities?: Capability[] }

function viewURL(view: View | undefined): string | undefined {
    if (!view || view.version !== 1 || view.kind !== 'link' || typeof view.url !== 'string') return
    try {
        const url = new URL(view.url)
        if ((url.protocol === 'https:' || url.protocol === 'http:') && !url.username && !url.password) return url.href
    } catch {
        return
    }
}

export function Home() {
    const [services, setServices] = useState<Service[]>([])
    const [error, setError] = useState('')

    useEffect(() => {
        const controller = new AbortController()
        const base = (import.meta.env.VITE_SERVICE_DIRECTORY_URL || '').replace(/\/$/, '')
        fetch(`${base}/v1/services`, {signal: controller.signal, credentials: 'include'})
            .then(response => {
                if (!response.ok) throw new Error('Service directory unavailable')
                return response.json()
            })
            .then(data => {
                if (!Array.isArray(data)) throw new Error('Invalid service directory response')
                setServices(data)
            })
            .catch(() => {
                if (!controller.signal.aborted) setError('Unable to load services.')
            })
        return () => controller.abort()
    }, [])

    return <main>
        <h1>Services</h1>
        {error && <p role="alert">{error}</p>}
        {services.map(service => <section key={service.serviceId}>
            <h2>{service.serviceId}</h2>
            <ul>
                {(Array.isArray(service.capabilities) ? service.capabilities : []).map((capability, index) => {
                    const url = viewURL(capability.view)
                    return url && <li key={`${capability.name}-${index}`}>
                        <a href={url} target="_blank" rel="noopener noreferrer">{capability.name}</a>
                    </li>
                })}
            </ul>
        </section>)}
    </main>
}