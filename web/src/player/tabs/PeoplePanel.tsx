import { Link } from "react-router";

import type { Video } from "../../api/client";
import { personFaceSrc } from "../../api/credits";
import type { WorkInfo, WorkPersonRole } from "../../api/workInfo";
import { creditDisplayName } from "../../credits/displayName";
import { personPath } from "../../credits/person/personPath";
import { t } from "../../i18n";
import { cn } from "../../lib/cn";
import { CardGrid } from "../../ui/patterns/card-grid";
import { PersonFace } from "../../ui/PersonFace";
import { PanelSection } from "./panelParts";

interface CreditRef {
  id: number;
  name: string;
  provisional: boolean;
}

interface CreditedPerson {
  person: CreditRef;
  imageRevision?: number;
  roles: WorkPersonRole[];
}

/** The credited people once each, in the work's order, with every role they hold. */
function creditedPeople(info: WorkInfo | undefined): CreditedPerson[] {
  const byId = new Map<number, CreditedPerson>();
  for (const entry of info?.people ?? []) {
    const known = byId.get(entry.person.id);
    if (known === undefined) {
      byId.set(entry.person.id, {
        person: entry.person,
        imageRevision: entry.imageRevision,
        roles: [entry.role],
      });
    } else if (!known.roles.includes(entry.role)) {
      known.roles.push(entry.role);
    }
  }
  return [...byId.values()];
}

function PersonName({ person, className }: { person: CreditRef; className?: string }) {
  const name = creditDisplayName(person);
  return (
    <span
      title={name}
      className={cn(
        "truncate text-sm",
        person.provisional ? "text-muted-foreground" : "text-foreground",
        className,
      )}
    >
      {name}
    </span>
  );
}

function Credits({ people }: { people: CreditedPerson[] }) {
  const roles = t.credits.personPage.roles;
  return (
    <CardGrid size="face">
      {people.map(({ person, imageRevision, roles: held }) => (
        <Link
          key={person.id}
          to={personPath(person.id)}
          className="flex min-w-0 flex-col items-start gap-1.5 rounded-md text-left transition-shadow hover:shadow-card-hover motion-reduce:transition-none"
        >
          <PersonFace
            src={personFaceSrc({ id: person.id, imageRevision })}
            name={creditDisplayName(person)}
            shape="scene"
          />
          <span className="flex w-full min-w-0 flex-col items-start gap-0.5">
            <PersonName person={person} className="w-full" />
            <span className="w-full truncate text-2xs text-muted-foreground">
              {held.map((role) => roles[role]).join(" · ")}
            </span>
          </span>
        </Link>
      ))}
    </CardGrid>
  );
}

/** The credited people, each a link to the person's page. */
export default function PeoplePanel({ video }: { video: Video }) {
  return (
    <PanelSection title={t.player.tabs.credits}>
      <Credits people={creditedPeople(video.workInfo)} />
    </PanelSection>
  );
}
