// A collection (a film series such as a trilogy): its backdrop, name and
// description, and the movies the profile can see as a poster grid, in the
// server's order (release year, then title).
import { A, useNavigate, useParams } from "@solidjs/router";
import { For, Show, type JSX } from "solid-js";
import { ApiError } from "@yomiwatch/sdk/api/errors";
import { imageUrl } from "@yomiwatch/sdk/api/images";
import type { Collection } from "@yomiwatch/sdk/api/types";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { ErrorText, failureText } from "../ui/ErrorText";
import { backFallback, canGoBack } from "./back";
import { createLoad } from "./load";
import { LoadError } from "./LoadError";
import { PosterCard } from "./PosterCard";
import { bannerPosition } from "./focus";
import { SkeletonGrid } from "../ui/Skeletons";

/** Codes that mean the collection is not there for this profile: a message, not an error. */
const NOT_FOUND = new Set(["item_not_found", "not_found"]);

export default function CollectionPage(): JSX.Element {
  const params = useParams();
  // An id that is not a number cannot be a collection: no request.
  const id = () => (/^[1-9]\d*$/.test(params.id ?? "") ? Number(params.id) : undefined);
  return (
    <Show when={id()} keyed fallback={<CollectionNotFound />}>
      {(n) => <CollectionLoad id={n} />}
    </Show>
  );
}

function CollectionLoad(props: { id: number }): JSX.Element {
  const session = useSession();
  const load = createLoad((signal) => session.tv.collection(props.id, signal));
  // None of its movies is visible to this profile (or it does not exist): a message, not an error.
  const notFound = () => {
    const e = load.error();
    return e instanceof ApiError && NOT_FOUND.has(e.code);
  };
  return (
    <Show
      when={load.error() === undefined}
      fallback={
        <Show when={notFound()} fallback={<LoadError error={load.error()} retry={load.retry} />}>
          <CollectionNotFound />
        </Show>
      }
    >
      <Show when={load.data()} fallback={<SkeletonGrid />}>
        {(c) => <CollectionView collection={c()} staleError={load.staleError()} />}
      </Show>
    </Show>
  );
}

function CollectionNotFound(): JSX.Element {
  return (
    <div class="unavailable">
      <p class="error-text" role="alert">
        {t("collection.notFound")}
      </p>
      <A class="btn btn-outline" href="/">
        {t("detail.toHome")}
      </A>
    </div>
  );
}

function CollectionView(props: { collection: Collection; /** The quiet reload after a watched change failed. */ staleError?: unknown }): JSX.Element {
  const session = useSession();
  const navigate = useNavigate();
  const c = () => props.collection;
  const backdrop = () => imageUrl(session.tv, c().images.backdrop, 1920);
  const position = () => bannerPosition(c().images, c().images.backdrop);

  function goBack() {
    if (canGoBack()) window.history.back();
    else navigate(backFallback("collection"));
  }

  return (
    <article class="detail">
      <section class="banner banner-detail" aria-label={c().name}>
        <button type="button" class="detail-back" onClick={goBack}>
          <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" aria-hidden="true">
            <path d="M19 12H5M11 6l-6 6 6 6" />
          </svg>
          {t("detail.back")}
        </button>
        <Show when={backdrop()}>{(s) => <img class="banner-bg" src={s()} alt="" fetchpriority="high" decoding="async" style={{ "object-position": position() }} />}</Show>
        <div class="banner-shade" />
        <div class="banner-body">
          <h1 class="banner-title">{c().name}</h1>
          <p class="banner-meta">{t("home.collectionCount", { count: c().items.length })}</p>
          <Show when={c().overview}>{(o) => <p class="banner-overview">{o()}</p>}</Show>
        </div>
      </section>
      <div class="browse">
        <Show when={props.staleError !== undefined}>
          <ErrorText message={failureText(props.staleError)} />
        </Show>
        <ul class="grid" aria-label={t("collection.movies")}>
          <For each={c().items}>
            {(it) => (
              <li>
                <PosterCard item={it} />
              </li>
            )}
          </For>
        </ul>
      </div>
    </article>
  );
}
