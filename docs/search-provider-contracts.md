# Search provider contracts

Reviewed 2026-12-27. This page covers the web search APIs that need a key and
were added or changed on that date: what each adapter relies on, where it was
read, and what is still unproven. The answer providers have
[their own audit](web-answer-provider-audit.md).

## What is proven

**No request was sent to any of these services.** The adapters follow the
providers' published references, and every fixture is synthetic: the documented
fields filled with made-up pages. The tests show that Searchwire sends what the
references ask for and reads what they promise. They do not show that a real
key is accepted, that prices are charged as listed, or how good the results are.

To close that gap for a provider whose key you have, send one real search to
each source you name. Each one is a billed request:

```sh
KEENABLE_API_KEY=... SEARCHWIRE_LIVE_SOURCES=keenable go test -run TestLiveKeyedSources -v .
```

## Sources

| Source | Request | Reference | Notes |
| --- | --- | --- | --- |
| `keenable` | `POST https://api.keenable.ai/v1/search`, `X-API-Key` | [Search](https://docs.keenable.ai/api-reference/search.md), [errors](https://docs.keenable.ai/errors.md), [limits](https://docs.keenable.ai/rate-limits.md), [pricing](https://docs.keenable.ai/pricing.md) | `max_results` 1 to 50. Unknown parameters are refused, so a renamed field would show as a 400. `disable_cards` leaves out text that Keenable writes itself. |
| `exa` | `POST https://api.exa.ai/search`, `x-api-key` | [Search](https://exa.ai/docs/reference/search), [guide](https://exa.ai/docs/reference/search-api-guide-for-coding-agents), [pricing](https://exa.ai/docs/reference/pricing.md), [limits](https://exa.ai/docs/reference/rate-limits.md) | Results have no text unless `contents` asks for it; highlights are included in the price. `title` can be null. |
| `youcom` | `POST https://ydc-index.io/v1/search`, `X-API-Key` | [Search](https://you.com/docs/api-reference/search/v1-search.md), [billing](https://you.com/docs/administration/billing.md), [limits](https://you.com/docs/rate-limits) | `count` 1 to 100 at one price. News comes back in `results.web`. `results.knowledge` is ignored: it holds answers, not pages. |
| `parallel` | `POST https://api.parallel.ai/v1/search`, `x-api-key` | [Search](https://docs.parallel.ai/api-reference/search/search.md), [modes](https://docs.parallel.ai/search/modes.md), [pricing](https://docs.parallel.ai/getting-started/pricing.md) | `max_results` belongs in `advanced_settings`. The reference suggests queries of 3 to 6 words and an `objective`; Searchwire sends the caller's query as it is and no objective. No limit on query length was found. |
| `perplexity` | `POST https://api.perplexity.ai/search`, Bearer | [Search](https://docs.perplexity.ai/api-reference/search-post.md), [pricing](https://docs.perplexity.ai/docs/getting-started/pricing.md) | Read from copies stored in October 2026. `max_results` up to 20. |
| `tavily`, `tavilynews` | `POST https://api.tavily.com/search`, Bearer | [Search](https://docs.tavily.com/documentation/api-reference/endpoint/search.md) | `max_results` up to 20. `topic: news` adds `published_date` in RFC 1123 form. |
| `bravenews` | `GET https://api.search.brave.com/res/v1/news/search`, `X-Subscription-Token` | [News](https://api-dashboard.search.brave.com/api-reference/news/news_search/get), [pricing](https://api-dashboard.search.brave.com/documentation/pricing) | `count` up to 50. |
| `brave` media | `GET .../res/v1/images/search` and `.../videos/search` | [Images](https://api-dashboard.search.brave.com/api-reference/images/image_search), [videos](https://api-dashboard.search.brave.com/api-reference/videos/video_search/get) | Images: `count` up to 200 and no offset, so page N asks for N pages and keeps the last. Videos: `count` up to 50, 10 pages. |

## Shared indexes

Fusion gives each index one vote per page. A source belongs to another's family
only when its provider says where its results come from:

- **Google:** `startpage`, `serper`, `serpernews`, `serperscholar`. Startpage's
  support says it sends queries to
  [Google and Bing](https://discuss.privacyguides.net/t/startpage-update-no-longer-uses-google-results/14404)
  (quoted there in 2023), so this slightly undercounts a page that came from Bing.
- **Brave:** `brave`, `bravenews`. **Tavily:** `tavily`, `tavilynews`.

[Keenable](https://docs.keenable.ai/), [Exa](https://exa.ai/blog/best-ai-search-apis),
[You.com](https://you.com/apis), [Parallel](https://parallel.ai/products/search),
[Perplexity](https://community.perplexity.ai/t/introducing-the-perplexity-search-api/4738),
and Brave each say that they run their own index. Nothing that was read says
where Tavily's results come from, so it counts as its own.

## Terms worth knowing

This is a reading by a developer, not legal advice. Searchwire keeps no results
beyond the call, but the program that uses it might.

- **Brave:** its [terms](https://api-dashboard.search.brave.com/documentation/resources/terms-of-service)
  forbid storing results beyond what running the application needs, reselling
  them, using them to train or evaluate AI models, and combining the API with
  services Brave has not authorised, except in the customer's own application.
- **Keenable:** its [terms](https://keenable.ai/page/terms-of-use) forbid reselling
  the service, building a competing one, and benchmarking it against competitors
  without consent. Queries may be used to improve the service.
- **Parallel:** its [terms](https://parallel.ai/customer-terms.md) forbid serving
  one query's stored output to other customers, and any competing use.
- **You.com:** its [policy](https://you.com/acceptable-use-policy-may-2026) forbids
  storing significant portions of the content for reuse without a contract.
