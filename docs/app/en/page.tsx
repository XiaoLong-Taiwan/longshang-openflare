import type { Metadata } from 'next';
import { LandingPage } from '@/components/landing-page';

export const metadata: Metadata = {
  title: 'Self-Hosted Distributed Edge Network',
  description:
    'OpenFlare is a fully open-source CDN platform providing distributed caching, DNS traffic steering, edge WAF, and encrypted tunnels.',
};

export default function EnglishHomePage() {
  return <LandingPage locale="en" />;
}
