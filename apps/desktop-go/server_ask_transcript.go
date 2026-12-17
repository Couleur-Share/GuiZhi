package main

import (
	"context"
	"net/http"
	"strings"

	"guizhi-mygo-shell/aiflow"
)

type askPassage struct {
	Warning     string `json:"warning,omitempty"`
	includeBody bool
	query       string
	ID          string `json:"id"`
	Title       string `json:"title"`
	aiflow.QAClip
	More []aiflow.QAClip   `json:"more,omitempty"`
	Tier aiflow.SourceTier `json:"-"`
}

type askSources struct {
	IncludeScreen     bool `json:"includeScreen"`
	IncludeFrameNotes bool `json:"includeFrameNotes"`
}

// 交替取各路资料和片段。先为主动选用的笔记保留位置，避免同一视频的长转写占满预算。
func (l *Library) askPassages(ctx context.Context, query, itemID string, sources askSources) ([]askPassage, error) {
	var groups [][]askPassage
	if sources.IncludeFrameNotes {
		corrections, err := l.correctedWikiClips(ctx, query, itemID)
		if err != nil {
			return nil, err
		}
		if len(corrections) > 0 {
			groups = append(groups, corrections)
		}
	}
	for _, kind := range []string{"notes", "transcript", "screen"} {
		if kind == "notes" && !sources.IncludeFrameNotes || kind == "screen" && !sources.IncludeScreen {
			continue
		}
		group, err := l.askMatches(ctx, query, itemID, kind)
		if err != nil {
			return nil, err
		}
		groups = append(groups, group)
	}
	if len(groups) == 1 {
		return groups[0], nil
	}
	merged := []askPassage{}
	byID := make(map[string]bool)
	for i := 0; i < 5; i++ {
		for _, group := range groups {
			if i >= len(group) {
				continue
			}
			p := group[i]
			if !byID[p.ID] && len(merged) < 5 {
				byID[p.ID] = true
				merged = append(merged, p)
			}
		}
	}
	for i, p := range merged {
		var lanes [][]aiflow.QAClip
		seenNotes := map[int64]bool{}
		for _, group := range groups {
			for _, hit := range group {
				if hit.ID == p.ID && hit.Position.UpdatedAt == p.Position.UpdatedAt {
					// 同一篇既命中过期页又命中全文时，保留最新补充，不再重复提供旧回答。
					var lane []aiflow.QAClip
					for _, clip := range hit.clips() {
						if id := clip.Position.NoteID; id != 0 {
							if seenNotes[id] {
								continue
							}
							seenNotes[id] = true
						}
						lane = append(lane, clip)
					}
					lanes = append(lanes, lane)
				}
			}
		}
		var clips []aiflow.QAClip
		for j := range transcriptPassageSize {
			for _, lane := range lanes {
				if j < len(lane) && len(clips) < transcriptPassageSize {
					clips = append(clips, lane[j])
				}
			}
		}
		merged[i].More = clips[1:]
	}
	return merged, nil
}

func (l *Library) askMatches(ctx context.Context, query, itemID string, kind string) ([]askPassage, error) {
	mode, limit := "recall", 5.0
	q := ListQuery{Search: query, SearchMode: &mode, IncludeArchived: true, transcriptOnly: true, screenOnly: kind == "screen", notesOnly: kind == "notes", noteEvidence: kind == "notes", excludeLocal: true, Limit: &limit}
	if itemID != "" {
		q.onlyIDs = []string{itemID}
	}
	page, err := l.knowledgeList(ctx, q)
	if err != nil {
		return nil, err
	}
	out := []askPassage{}
	for _, e := range page.(map[string]any)["entries"].([]map[string]any) {
		var clips []aiflow.QAClip
		for _, p := range e["passages"].([]map[string]any) {
			quote := str(p["snippet"])
			if p["startMs"] == nil || aiflow.EvidenceText(quote) != quote {
				continue
			}
			if kind == "notes" {
				at := asInt(p["startMs"])
				end := at
				if p["secondStartMs"] != nil {
					end = asInt(p["secondStartMs"])
				}
				clips = append(clips, aiflow.QAClip{Snippet: quote, Position: aiflow.TranscriptPosition{
					NoteID: asInt(p["noteId"]), NoteVersion: str(p["noteVersion"]), StartMS: at, EndMS: end, UpdatedAt: asInt(e["updatedAt"]),
				}})
				continue
			}
			if kind == "screen" {
				// OCR 引用只定位视频帧，不将其误当成文字稿中的句子。
				at := asInt(p["startMs"])
				clips = append(clips, aiflow.QAClip{Snippet: quote, Position: aiflow.TranscriptPosition{
					Screen: true, StartMS: at, EndMS: at, UpdatedAt: asInt(e["updatedAt"]),
				}})
				continue
			}
			clips = append(clips, aiflow.QAClip{Snippet: quote,
				Position: aiflow.TranscriptPosition{StartMS: asInt(p["startMs"]), EndMS: asInt(p["endMs"]),
					TextOffset: p["textOffset"].(int), MatchText: str(p["matchText"]),
					PlaybackURL: str(p["playbackUrl"]), UpdatedAt: asInt(e["updatedAt"])}})
		}
		if len(clips) > 0 {
			out = append(out, askPassage{query: query, ID: str(e["id"]), Title: str(e["title"]),
				Tier:   aiflow.ClassifySourceTier(str(e["sourceOrigin"]), str(e["userNote"])),
				QAClip: clips[0], More: clips[1:]})
		}
	}
	return out, nil
}

func (s *HTTPServer) handleAskPassages(w http.ResponseWriter, r *http.Request, _ principal) {
	var req struct {
		Query string `json:"query"`
		askSources
		ItemID string `json:"itemId"`
	}
	if !readJSONBody(w, r, 16384, &req) {
		return
	}
	passages, err := s.opts.Lib.askPassages(r.Context(), req.Query, req.ItemID, req.askSources)
	if err != nil {
		respondError(w, 500, "读取问答片段失败")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respondJSON(w, 200, passages)
}

func (p askPassage) clips() []aiflow.QAClip {
	return append([]aiflow.QAClip{p.QAClip}, p.More...)
}

// 每轮独立保留检索候选，阅读时复核条目版本和原句。
func (s *serverQAStore) withAskPassages(deps *aiflow.QADeps, sources askSources) {
	l := s.lib
	search, read := deps.SearchItems, deps.ReadItem
	found := map[string]askPassage{}
	deps.SearchItems = func(ctx context.Context, query string, limit int) ([]aiflow.SearchHit, error) {
		hits, err := search(ctx, query, limit)
		if err != nil {
			return nil, err
		}
		passages, err := l.askPassages(ctx, query, "", sources)
		if err != nil {
			return nil, err
		}
		for _, h := range hits {
			delete(found, h.ID)
		}
		if len(passages) == 0 {
			return hits, nil
		}
		var clips []aiflow.SearchHit
		for _, p := range passages {
			if p.Warning != "" {
				s.skipped = true
			}
			for _, hit := range hits {
				if hit.ID == p.ID {
					p.includeBody = true
					break
				}
			}
			found[p.ID] = p
			clips = append(clips, aiflow.SearchHit{ID: p.ID, Title: p.Title, Snippet: p.Snippet, MatchText: p.Snippet, Tier: p.Tier, Position: &p.Position})
		}
		results := aiflow.MergeHybridResults(clips, hits, limit)
		for _, hit := range results {
			if hit.Position != nil {
				s.screenMatched = s.screenMatched || hit.Position.Screen
				s.noteMatched = s.noteMatched || hit.Position.NoteID != 0
			}
		}
		return results, nil
	}
	deps.ReadItem = func(ctx context.Context, id string) (*aiflow.QAItemContent, error) {
		item, err := read(ctx, id)
		if err != nil || item == nil {
			return item, err
		}
		p, ok := found[id]
		if !ok {
			return item, nil
		}
		// 校正不改变条目版本。阅读前按原检索词复核本条目，失效时不扩大到整篇。
		if sources.IncludeScreen || sources.IncludeFrameNotes {
			current, err := l.askPassages(ctx, p.query, id, sources)
			if err != nil {
				return nil, err
			}
			if len(current) == 0 || current[0].Position.UpdatedAt != p.Position.UpdatedAt {
				return nil, nil
			}
			p.QAClip, p.More = current[0].QAClip, current[0].More
		}
		if item.UpdatedAt != nil && *item.UpdatedAt == p.Position.UpdatedAt {
			for _, clip := range p.clips() {
				if clip.Position.Screen {
					s.screenMatched = true
				} else if clip.Position.NoteID != 0 {
					s.noteMatched = true
				} else {
					if item.Transcript == nil || !strings.Contains(*item.Transcript, clip.Snippet) {
						continue
					}
					if item.TranscriptVersion == "" {
						item.TranscriptVersion = askTranscriptVersion(*item.Transcript)
					}
				}
				item.Clips = append(item.Clips, clip)
			}
		}
		if !p.includeBody {
			item.Content, item.Transcript = "", nil
		}
		return item, nil
	}
}
