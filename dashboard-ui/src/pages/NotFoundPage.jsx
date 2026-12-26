import { Link } from "@tanstack/react-router";
import { Button, Empty } from "@/components/geass-ui";

export function NotFoundPage() {
  return <Empty title="Page not found" action={<Button component={Link} to="/projects" style={{ alignSelf: "center" }}>Open projects</Button>} />;
}
