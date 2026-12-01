// Profiles: who watches on the TV, grouped by
// household. Each household is a section with its name, "N TVs", "N
// profiles" and "Edit household", also when there is only one (the default
// household, which can be renamed).
// A row shows the colour avatar, the name with the age limit chip (the label
// of the rating country, see ratings.ts), whether it has a PIN (lock) and
// "Edit". Every change reloads households and
// profiles (the counts change with them).
import { A } from "@solidjs/router";
import { createSignal, For, onMount, Show } from "solid-js";
import { toApiError, type ApiError } from "../api/client";
import type { Household, Profile } from "../api/types";
import Button from "../components/Button";
import MenuButton from "../components/MenuButton";
import Icon from "../components/Icon";
import LoadError from "../components/LoadError";
import Meta from "../components/Meta";
import PageLoading from "../components/PageLoading";
import HouseholdDialog from "../dialogs/HouseholdDialog";
import ProfileDialog, { ProfileAvatar } from "../dialogs/ProfileDialog";
import { t, tParts } from "../i18n";
import { cachedQuery, fetchQuery, registerPrefetch } from "../queries";
import { currentRatingSystem, ratingLabel, useRatingSystem } from "../ratings";
import AppPage from "./AppPage";

interface Data {
  households: Household[];
  profiles: Profile[];
}

function ProfileRow(props: { profile: Profile; onEdit(): void }) {
  const limit = () => {
    const age = props.profile.maxAge ?? 0;
    return ratingLabel(currentRatingSystem(), age)?.label ?? String(age);
  };
  return (
    <li class="row profile-row">
      <ProfileAvatar profile={props.profile} />
      <span class="row-main">
        <span class="row-title">
          {props.profile.name}
          <Show when={props.profile.maxAge !== null}>
            <span class="age-chip">{t("profiles.upTo", { label: limit() })}</span>
          </Show>
        </span>
        <span class="row-sub">{props.profile.hasPin ? t("profiles.kindPin") : t("profiles.kind")}</span>
      </span>
      <Show when={props.profile.hasPin}>
        <Icon name="lock" class="profile-lock" label={t("profiles.pinOn")} />
      </Show>
      <Button size="sm" aria-label={t("profiles.editNamed", { name: props.profile.name })} onClick={() => props.onEdit()}>
        {t("profiles.edit")}
      </Button>
    </li>
  );
}

registerPrefetch("/profiles", ["/households", "/profiles"]);

/** The lists kept from an earlier visit, if both are. */
function cachedData(): Data | undefined {
  const households = cachedQuery<Household[]>("/households");
  const profiles = cachedQuery<Profile[]>("/profiles");
  return households && profiles ? { households, profiles } : undefined;
}

export default function Profiles() {
  // Loads the rating labels for the age limit chips (and the profile dialog).
  useRatingSystem();
  // Shown at once when kept from an earlier visit, refreshed on mount.
  const [data, setData] = createSignal<Data | undefined>(cachedData());
  const [loadError, setLoadError] = createSignal<ApiError>();
  // Open dialogs: "add" or the profile / household to edit.
  const [profileDialog, setProfileDialog] = createSignal<{ existing?: Profile }>();
  const [householdDialog, setHouseholdDialog] = createSignal<{ existing?: Household }>();
  // Only the answer to the latest load counts.
  let seq = 0;

  async function load() {
    const n = ++seq;
    try {
      const [households, profiles] = await Promise.all([
        fetchQuery<Household[]>("/households"),
        fetchQuery<Profile[]>("/profiles"),
      ]);
      if (n !== seq) return;
      setData({ households, profiles });
      setLoadError(undefined);
    } catch (e) {
      if (n === seq) setLoadError(toApiError(e));
    }
  }
  onMount(() => void load());

  const households = () => data()?.households ?? [];
  const profiles = () => data()?.profiles ?? [];
  const profilesOf = (id: number) => profiles().filter((p) => p.householdId === id);
  const profileById = (id: number) => profiles().find((p) => p.id === id);

  /** A list of profiles, by id so a reload keeps the rows (and the focus). */
  function ProfileList(props: { ids: number[]; empty: string }) {
    return (
      <Show when={props.ids.length > 0} fallback={<p class="card-list profiles-empty">{props.empty}</p>}>
        <ul class="card-list">
          <For each={props.ids}>
            {(id) => (
              <Show when={profileById(id)}>
                {(p) => <ProfileRow profile={p()} onEdit={() => setProfileDialog({ existing: p() })} />}
              </Show>
            )}
          </For>
        </ul>
      </Show>
    );
  }

  const usersLink = () => <A href="/users">{t("nav.users")}</A>;

  return (
    <AppPage nav="profiles">
      <header class="page-header">
        <div class="page-header-text">
          <h1>{t("nav.profiles")}</h1>
          <p class="page-intro">{tParts("profiles.intro", { users: usersLink() })}</p>
        </div>
        <MenuButton
          variant="primary"
          label={t("profiles.addMenu")}
          items={[
            { label: t("profiles.addMenuProfile"), disabled: !data(), onSelect: () => setProfileDialog({}) },
            { label: t("profiles.addMenuHousehold"), onSelect: () => setHouseholdDialog({}) },
          ]}
        />
      </header>

      <LoadError
        error={loadError()}
        stale={data() !== undefined}
        onRetry={() => {
          setLoadError(undefined);
          void load();
        }}
      />
      <Show when={!data() && !loadError()}>
        <PageLoading />
      </Show>

      <Show when={data()}>
        <Show when={households().length > 0} fallback={<ProfileList ids={profiles().map((p) => p.id)} empty={t("profiles.empty")} />}>
          <For each={households().map((h) => h.id)}>
            {(id) => (
              <Show when={households().find((h) => h.id === id)}>
                {(h) => (
                  <section class="household" aria-labelledby={`household-${id}`}>
                    <div class="household-head">
                      <h2 id={`household-${id}`}>{h().name}</h2>
                      <span class="household-counts">
                        <Icon name="tv" size={16} />
                        <Meta parts={[t("profiles.tvs", { count: h().deviceCount }), t("profiles.profiles", { count: profilesOf(id).length })]} />
                      </span>
                      <span class="spacer" />
                      <Button variant="ghost" size="sm" onClick={() => setHouseholdDialog({ existing: h() })}>
                        {t("profiles.editHousehold")}
                      </Button>
                    </div>
                    <ProfileList
                      ids={profilesOf(id).map((p) => p.id)}
                      empty={households().length === 1 ? t("profiles.empty") : t("profiles.householdEmpty")}
                    />
                  </section>
                )}
              </Show>
            )}
          </For>
        </Show>
      </Show>

      <Show when={profileDialog()} keyed>
        {(d) => (
          <ProfileDialog
            existing={d.existing}
            households={households()}
            profiles={profiles()}
            onClose={() => setProfileDialog(undefined)}
            onChanged={() => void load()}
          />
        )}
      </Show>

      <Show when={householdDialog()} keyed>
        {(d) => (
          <HouseholdDialog
            existing={d.existing}
            profiles={d.existing ? profilesOf(d.existing.id) : []}
            last={households().length <= 1}
            onClose={() => setHouseholdDialog(undefined)}
            onChanged={() => void load()}
          />
        )}
      </Show>
    </AppPage>
  );
}
