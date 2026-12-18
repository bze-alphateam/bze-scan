import type { Metadata } from "next";

import { GuardianPage } from "@/components/guardian/guardian-page";
import { shareMeta } from "@/lib/page-meta";

const description = "The safety switches the guardian of BZE can use, which of them are on right now, and every time one was pulled or undone.";

export const metadata: Metadata = {
  title: "Guardian",
  description,
  ...shareMeta("Guardian", description),
};

export default function GuardianRoute() {
  return <GuardianPage />;
}
