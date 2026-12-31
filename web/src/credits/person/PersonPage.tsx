import { useParams } from "react-router";

import { useAssistantScreen } from "../../assistant/AssistantProvider";
import type { Person } from "../../api/credits";
import { t } from "../../i18n";
import { ProfilePage } from "../../ui/patterns/profile-page";
import { CreditPageStatus } from "../CreditPageStatus";
import { creditDisplayName } from "../displayName";
import { useCreditMergeDelete } from "../useCreditMergeDelete";
import PersonFaceControl from "./PersonFaceControl";
import { personPath } from "./personPath";
import PersonGone from "./PersonGone";
import { personFactsCard, PersonIdentity } from "./PersonProfile";
import { PersonShelves } from "./PersonVideos";
import { useLocalToday } from "./useLocalToday";
import { parsePersonId, useRoutedPerson } from "./usePerson";

const text = t.credits.personPage;

/** `/people/:id`: the person's face and profile above their videos, one shelf per role. */
export default function PersonPage() {
  const { id } = useParams();
  const personId = parsePersonId(id);
  // A new id (after a merge) starts from a fresh read.
  return <PersonScreen key={personId ?? "none"} id={personId} />;
}

function PersonScreen({ id }: { id: number | null }) {
  const { state, person, reload, replace, markGone } = useRoutedPerson(
    id,
    creditDisplayName,
  );
  useAssistantScreen({
    name: person === undefined ? undefined : creditDisplayName(person),
  });

  if (state.kind !== "ready") {
    return (
      <CreditPageStatus
        state={state}
        profileLabel={text.profile}
        faceClassName="aspect-portrait w-full"
        failedTitle={text.loadFailed}
        gone={<PersonGone />}
        onRetry={reload}
      />
    );
  }
  return <PersonShown person={state.credit} replace={replace} markGone={markGone} />;
}

function PersonShown({
  person,
  replace,
  markGone,
}: {
  person: Person;
  replace: (next: Person | ((current: Person) => Person)) => void;
  markGone: () => void;
}) {
  const today = useLocalToday();
  const { openMerge, openDelete, dialogs } = useCreditMergeDelete({
    kind: "person",
    credit: person,
    pageOf: personPath,
    listPath: "/people",
    markGone,
  });

  return (
    <ProfilePage
      profileLabel={text.profile}
      face={<PersonFaceControl person={person} onChanged={replace} onGone={markGone} />}
      identity={
        <PersonIdentity
          person={person}
          today={today}
          onMerge={openMerge}
          onDelete={openDelete}
        />
      }
      facts={personFactsCard(person, today)}
    >
      <PersonShelves personId={person.id} />
      {dialogs}
    </ProfilePage>
  );
}
