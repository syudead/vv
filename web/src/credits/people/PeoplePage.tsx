import { Cake, CakeSlice, Users } from "lucide-react";
import { useState } from "react";

import type { Person } from "../../api/credits";
import { t } from "../../i18n";
import type { SortOption } from "../../videoList/SortControls";
import { CreditGridPage } from "../CreditGridPage";
import { serializeCreditGridCriteria } from "../creditGrid";
import { personPath } from "../person/personPath";
import { useLocalToday } from "../person/useLocalToday";
import {
  type AgeSort,
  fetchPeoplePage,
  parsePeopleCriteria,
  type PeopleCriteria,
  readPeopleSort,
} from "./peopleCriteria";
import { PersonCard } from "./PersonCard";

const grid = t.credits.peopleGrid;

const ageSorts: readonly SortOption<AgeSort>[] = [
  { value: "ageAsc", label: grid.youngestFirst, icon: CakeSlice },
  { value: "ageDesc", label: grid.oldestFirst, icon: Cake },
];

const initialQuery: PeopleCriteria & { search: string } = {
  query: "",
  search: "",
  sort: "name",
  favorite: false,
};

/** `/people`: a grid of face cards paged 100 at a time; each card opens the person page. */
export default function PeoplePage() {
  const today = useLocalToday();
  const [preferredSort] = useState(readPeopleSort);
  return (
    <CreditGridPage<Person, PeopleCriteria, AgeSort>
      kind="person"
      fetchPage={fetchPeoplePage}
      initialQuery={initialQuery}
      parse={(params) => parsePeopleCriteria(params, preferredSort)}
      serialize={serializeCreditGridCriteria}
      extraSorts={ageSorts}
      cardSize="face"
      emptyIcon={<Users aria-hidden="true" />}
      noFavorites={grid.noFavorites}
      newDialog={grid.newDialog}
      pagePath={personPath}
      renderCard={(person, onToggleFavorite) => (
        <PersonCard
          key={person.id}
          person={person}
          today={today}
          onToggleFavorite={onToggleFavorite}
        />
      )}
    />
  );
}
