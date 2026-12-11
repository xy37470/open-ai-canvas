package skills

import "yingce/backend/internal/repository"

var retiredBuiltinSkillIDs = map[repository.BuiltinSkillOrigin][]string{
	{Owner: "yingce-system", Source: 3}:   {"yingce-image-layer-split", "yingce-image-annotation", "yingce-image-editing", "yingshi-drama-workshop"},
	{Owner: "yingce-official", Source: 1}: {"doubao-audio-prompt"},
	{Owner: "community-itswyatt-k", Source: 3}: {
		"16000000000073", "16000000000074", "16000000000075", "16000000000076", "16000000000077", "16000000000078", "16000000000079", "16000000000080",
		"16000000000081", "16000000000082", "16000000000083", "16000000000084", "16000000000085", "16000000000086", "16000000000087", "16000000000088",
		"16000000000089", "16000000000090", "16000000000091", "16000000000092", "16000000000093", "16000000000094", "16000000000095", "16000000000096",
		"16000000000097", "16000000000098", "16000000000099", "16000000000100", "16000000000101", "16000000000102", "16000000000103", "16000000000104",
		"16000000000105", "16000000000107",
	},
	{Owner: "3389173376777104", Source: 3}: {
		"14519800321292", "14811816960268", "14811816960524", "14811816961036", "14811816961292", "14811816961804", "14811816962060", "14811816962316", "14811816962572",
		"14889292801804", "14889292802060", "14889899551756", "14889899552012", "15215320902412", "15434297644556", "15507072002828",
	},
	{Owner: "716525502212411", Source: 3}:  {"14811816981260", "14811816981004"},
	{Owner: "3848725071922103", Source: 3}: {"14811816981772", "14811816982028"},
	{Owner: "4092861887036432", Source: 3}: {"14811816983308"},
	{Owner: "74388668110", Source: 3}:      {"14811816982540", "14811816982796", "14811816983052", "14811816982284"},
	{Owner: "2942753786051223", Source: 3}: {"14811816981516"},
	{Owner: "523825634358920", Source: 3}:  {"14811816970252"},
	{Owner: "3079066076849383", Source: 3}: {"14811816970508"},
	{Owner: "2700000800279699", Source: 3}: {"14811816980748"},
	{Owner: "1814655359525112", Source: 3}: {"14811816960780", "14811816969484", "14811816969740"},
	{Owner: "1146155086906115", Source: 3}: {"14811816969996"},
}

// retiredBuiltinSkillIDsExcept 过滤掉仍在包内发布的技能。
// 上游移除 pre-curated 目录时会把整批旧技能标记退役；本分支保留这些目录，
// 若不过滤，同步后它们会立刻变为已退役并从技能市场消失。
func retiredBuiltinSkillIDsExcept(shipped []string) map[repository.BuiltinSkillOrigin][]string {
	if len(shipped) == 0 {
		return retiredBuiltinSkillIDs
	}
	present := make(map[string]struct{}, len(shipped))
	for _, id := range shipped {
		present[id] = struct{}{}
	}
	filtered := make(map[repository.BuiltinSkillOrigin][]string, len(retiredBuiltinSkillIDs))
	for origin, ids := range retiredBuiltinSkillIDs {
		remaining := make([]string, 0, len(ids))
		for _, id := range ids {
			if _, ok := present[id]; ok {
				continue
			}
			remaining = append(remaining, id)
		}
		if len(remaining) > 0 {
			filtered[origin] = remaining
		}
	}
	return filtered
}
